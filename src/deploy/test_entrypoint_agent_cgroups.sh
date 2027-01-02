#!/usr/bin/env bash
# The entrypoint must hand the container's cgroup to the unprivileged hive user
# before it drops root, or per-agent memory limits never turn on (#29626).
#
# Runs the real function, extracted from entrypoint.sh, against a fake cgroup
# directory. What the kernel does with it (the limits hold, the runaway is
# killed, an agent cannot undo it) is probe_podman_agent_cgroups.sh, in the
# rootful Podman lane.
#
# Run: bash src/deploy/test_entrypoint_agent_cgroups.sh
set -uo pipefail

ENTRYPOINT="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)/entrypoint.sh"
PASS=0
FAIL=0
pass() { echo "  PASS: $1"; PASS=$((PASS + 1)); }
fail() { echo "  FAIL: $1"; [ -n "${2:-}" ] && echo "        $2"; FAIL=$((FAIL + 1)); }

TMP="$(mktemp -d)"
trap 'rm -rf "$TMP"' EXIT

sed -n '/^hive_delegate_agent_cgroups() {/,/^}/p' "$ENTRYPOINT" > "$TMP/funcs.sh"
if [ ! -s "$TMP/funcs.sh" ]; then
  fail "entrypoint defines hive_delegate_agent_cgroups"
  exit 1
fi

# chown to dev needs root; record the call instead.
mkdir -p "$TMP/bin"
cat > "$TMP/bin/chown" <<'SH'
#!/bin/sh
echo "$*" >> "$CHOWN_LOG"
SH
chmod +x "$TMP/bin/chown"

# new_case NAME: a container cgroup root holding two processes, plus one from
# outside the PID namespace (shown as 0).
new_case() {
  CG="$TMP/$1"
  mkdir -p "$CG/hive"
  echo "0::/" > "$CG.self"
  echo "cpuset cpu io memory pids" > "$CG/cgroup.controllers"
  printf '1\n0\n42\n' > "$CG/cgroup.procs"
  echo max > "$CG/memory.max"
  : > "$CG/cgroup.subtree_control"
  : > "$CG/hive/cgroup.procs"
  : > "$CG.chown"
}

run_delegate() {
  env PATH="$TMP/bin:$PATH" CHOWN_LOG="$CG.chown" HIVE_CGROUP_ROOT="$CG" \
    HIVE_PROC_SELF_CGROUP="$CG.self" HIVE_AGENT_RESOURCE_LIMITS="${1:-}" \
    sh -ec ". '$TMP/funcs.sh'; hive_delegate_agent_cgroups"
}

expect_untouched() {
  if [ "$2" -eq 0 ] && [ ! -s "$CG/cgroup.subtree_control" ] && [ ! -s "$CG.chown" ] \
     && [ ! -s "$CG/hive/cgroup.procs" ]; then
    pass "$1"
  else
    fail "$1" "rc=$2 subtree=$(cat "$CG/cgroup.subtree_control") chown=$(cat "$CG.chown")"
  fi
}

echo "=== Entrypoint agent cgroup delegation (#29626) ==="

new_case writable
out="$(run_delegate)"; rc=$?
if [ "$rc" -eq 0 ] && [ "$(cat "$CG/cgroup.subtree_control")" = "+memory +cpu" ]; then
  pass "memory and cpu are enabled for child cgroups"
else
  fail "memory and cpu are enabled for child cgroups" "rc=$rc out=$out"
fi
# A plain file keeps only the last write; 0 must never be written.
if [ "$(cat "$CG/hive/cgroup.procs")" = "42" ]; then
  pass "processes move into the hive leaf"
else
  fail "processes move into the hive leaf" "got: $(cat "$CG/hive/cgroup.procs")"
fi
if [ "$(cat "$CG.chown")" = "dev $CG $CG/cgroup.procs" ]; then
  pass "dev gets the directory and cgroup.procs, and not memory.max"
else
  fail "dev gets the directory and cgroup.procs, and not memory.max" "chown: $(cat "$CG.chown")"
fi

new_case nocpu
echo "memory pids" > "$CG/cgroup.controllers"
run_delegate >/dev/null
if [ "$(cat "$CG/cgroup.subtree_control")" = "+memory" ]; then
  pass "memory alone is enabled when cpu is not available"
else
  fail "memory alone is enabled when cpu is not available"
fi

new_case off
run_delegate " OFF " >/dev/null
expect_untouched "HIVE_AGENT_RESOURCE_LIMITS=off changes nothing" $?

new_case nomemory
echo "cpu pids" > "$CG/cgroup.controllers"
run_delegate >/dev/null
expect_untouched "no memory controller changes nothing" $?

new_case hostns
echo "0::/system.slice/hive.service" > "$CG.self"
run_delegate >/dev/null
expect_untouched "a cgroup that is not the namespace root is left alone" $?

new_case hostroot
rm "$CG/memory.max"
run_delegate >/dev/null
expect_untouched "the host's root cgroup is left alone" $?

new_case readonly
rm "$CG/cgroup.subtree_control"
run_delegate >/dev/null; rc=$?
if [ "$rc" -eq 0 ] && [ ! -s "$CG.chown" ]; then
  pass "an unwritable cgroup does not stop the container from starting"
else
  fail "an unwritable cgroup does not stop the container from starting" "rc=$rc"
fi

# Defined is not enough: it must run as root, before the privilege drop.
call="$(grep -n '^  hive_delegate_agent_cgroups$' "$ENTRYPOINT" | cut -d: -f1)"
drop="$(grep -n 'exec setpriv ' "$ENTRYPOINT" | head -1 | cut -d: -f1)"
if [ -n "$call" ] && [ -n "$drop" ] && [ "$call" -lt "$drop" ]; then
  pass "the root phase delegates before dropping to dev"
else
  fail "the root phase delegates before dropping to dev" "call=${call:-none} drop=${drop:-none}"
fi

echo "=== $PASS passed, $FAIL failed ==="
[ "$FAIL" -eq 0 ]
