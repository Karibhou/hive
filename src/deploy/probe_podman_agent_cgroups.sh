#!/usr/bin/env bash
# probe_podman_agent_cgroups.sh — do per-agent memory limits really hold in a
# container started the way the shipped Quadlet unit starts it? (#29626)
#
# Uses the real kernel, the Unmask=/SecurityLabelType= values read out of
# quadlet/hive.container and the delegation function read out of entrypoint.sh,
# on the base image the hive image is built from. It checks that:
#
#   control    without the unit's settings the hive user cannot make a cgroup
#              (the reported bug), so a pass below means something
#   limit      with them, the hive user makes an agent cgroup with a finite
#              memory.max
#   kill       a process over that limit is killed and its neighbour lives
#   isolation  another UID can neither raise the limit nor leave the cgroup,
#              and the hive user cannot change the whole container's limit
#
# NOT covered: SELinux (the hosted runner has none) and real agent sessions.
#
# STORAGE SAFETY. As in probe_podman_rootful_netadmin.sh, every podman call is
# pinned to a throwaway store that this script creates and removes.
#
# Exit codes: 0 all as expected, 1 something was not, 78 prerequisite missing.
set -uo pipefail

HERE="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
UNIT="${HERE}/quadlet/hive.container"
NAME="hive-rootful-probe-cgroup-$$"

fail_prereq() { printf 'PREREQUISITE MISSING: %s\n' "$1" >&2; exit 78; }
command -v podman >/dev/null 2>&1 || fail_prereq "podman is not installed or not on PATH"
[[ "$(id -u)" -eq 0 ]] || fail_prereq "run as root (sudo)"

registry="$(sed -n 's/^ARG BASE_REGISTRY=//p' "${HERE}/../Dockerfile" | head -1)"
base="$(sed -n 's/^FROM \${BASE_REGISTRY}\/\(.*\) AS runtime$/\1/p' "${HERE}/../Dockerfile")"
[[ -n "$registry" && -n "$base" ]] || fail_prereq "cannot read the runtime base image from src/Dockerfile"
# Podman refuses a reference with both a tag and a digest on older versions.
IMAGE="${IMAGE:-${registry}/$(sed 's/:[^@]*@/@/' <<<"$base")}"

STORE="$(mktemp -d -p /var/tmp hive-rootful-probe-store-XXXXXX)"
WORK="$(mktemp -d)"
POD=(podman --root "${STORE}/graph" --runroot "${STORE}/run")
# shellcheck disable=SC2329 # invoked through the EXIT trap below
cleanup() {
  "${POD[@]}" rm -f -t 0 "$NAME" >/dev/null 2>&1
  rm -rf "$WORK" "$STORE" 2>/dev/null
  return 0
}
trap cleanup EXIT

failures=0
ok()  { printf '  ok: %s\n' "$1"; }
bad() { printf '  UNEXPECTED: %s\n' "$1"; failures=$((failures + 1)); }

unit_flags=()
while IFS='=' read -r key value; do
  case "$key" in
    Unmask) unit_flags+=(--security-opt "unmask=${value}") ;;
    SecurityLabelType) unit_flags+=(--security-opt "label=type:${value}") ;;
  esac
done < "$UNIT"

sed -n '/^hive_delegate_agent_cgroups() {/,/^}/p' "${HERE}/entrypoint.sh" > "${WORK}/delegate.sh"
# Root phase: what the entrypoint does, then the same drop to dev.
cat > "${WORK}/root.sh" <<'SH'
set -e
useradd -u 1001 -g node dev
if grep -q . /probe/delegate.sh; then
  . /probe/delegate.sh
  hive_delegate_agent_cgroups
fi
exec setpriv --reuid dev --regid node --init-groups sh /probe/dev.sh
SH
# dev phase: what src/crux/agentlimits does for each agent.
cat > "${WORK}/dev.sh" <<'SH'
cd /sys/fs/cgroup
for a in agent-a agent-b; do
  if ! mkdir "$a" || ! echo 134217728 > "$a/memory.max"; then
    echo PROBE-NO-CGROUP
    exit 3
  fi
  echo 0 > "$a/memory.swap.max" || true
done
sh -c 'echo $$ > agent-b/cgroup.procs; exec sleep 600' &
neighbour=$!
sh -c 'echo $$ > agent-a/cgroup.procs; exec node -e "const k=[];for(let i=0;i<40;i++)k.push(Buffer.alloc(10485760,1));console.log(\"PROBE-SURVIVED\")"'
echo "PROBE-RUNAWAY-STATUS $?"
kill -0 "$neighbour" && echo PROBE-NEIGHBOUR-ALIVE
echo max > memory.max && echo PROBE-CONTAINER-LIMIT-CHANGED
echo PROBE-READY
wait "$neighbour"
SH
# mktemp -d makes the directory 0700 and root's: dev must be able to read
# dev.sh after the drop, or nothing below is tested.
chmod -R a+rX "$WORK"

printf '== Hive per-agent cgroup limits under Podman (#29626) ==\nimage=%s\nunit flags: %s\n' \
  "$IMAGE" "${unit_flags[*]:-none}"
"${POD[@]}" pull -q "$IMAGE" >/dev/null || fail_prereq "cannot pull ${IMAGE}"

printf -- '\n--- control: no unit settings ---\n'
control="$(timeout 60 "${POD[@]}" run --rm --name "$NAME" -v "${WORK}:/probe:ro,Z" \
  --entrypoint sh "$IMAGE" /probe/root.sh 2>&1)"
if grep -q PROBE-NO-CGROUP <<<"$control"; then
  ok "the hive user cannot create an agent cgroup"
else
  bad "expected the hive user to be refused; got: ${control}"
fi

printf -- '\n--- with the unit settings ---\n'
"${POD[@]}" run -d --name "$NAME" "${unit_flags[@]}" -v "${WORK}:/probe:ro,Z" \
  --entrypoint sh "$IMAGE" /probe/root.sh >/dev/null || bad "the container did not start"
logs=""
for _ in $(seq 1 30); do
  logs="$("${POD[@]}" logs "$NAME" 2>&1)"
  grep -qE 'PROBE-(READY|NO-CGROUP)' <<<"$logs" && break
  sleep 1
done
sed 's/^/  log: /' <<<"$logs"

if ! grep -q PROBE-READY <<<"$logs"; then
  bad "the hive user could not set up agent cgroups"
else
  if grep -q 'PROBE-RUNAWAY-STATUS 137' <<<"$logs" && ! grep -q PROBE-SURVIVED <<<"$logs"; then
    ok "the process over its limit was killed"
  else
    bad "the process over its limit was not killed"
  fi
  if grep -q PROBE-NEIGHBOUR-ALIVE <<<"$logs"; then
    ok "the other agent kept running"
  else
    bad "the other agent died too"
  fi
  if grep -q PROBE-CONTAINER-LIMIT-CHANGED <<<"$logs"; then
    bad "the hive user changed the whole container's limit"
  else
    ok "the hive user cannot change the whole container's limit"
  fi
  # Also proves podman exec still works once the cgroup has children.
  limit="$("${POD[@]}" exec "$NAME" cat /sys/fs/cgroup/agent-a/memory.max 2>&1)"
  if [[ "$limit" == "134217728" ]]; then
    ok "memory.max of the agent is finite, read through podman exec"
  else
    bad "memory.max read through podman exec: ${limit}"
  fi
  escape="$("${POD[@]}" exec -u 2001:2001 "$NAME" sh -c '
    cd /sys/fs/cgroup
    { echo max > agent-a/memory.max; } 2>/dev/null && echo raised
    { echo $$ > cgroup.procs; } 2>/dev/null && echo left
    { echo $$ > hive/cgroup.procs; } 2>/dev/null && echo joined-hive
    mkdir agent-a/sub 2>/dev/null && echo nested
    echo checked' 2>&1)"
  if [[ "$escape" == "checked" ]]; then
    ok "an agent UID cannot raise its limit, change group or nest one"
  else
    bad "an agent UID got through: ${escape}"
  fi
fi

printf '\nSUMMARY: %d unexpected result(s)\n' "$failures"
[[ "$failures" -eq 0 ]]
