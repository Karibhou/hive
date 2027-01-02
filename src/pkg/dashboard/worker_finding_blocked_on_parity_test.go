package dashboard

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

// worker_finding_blocked_on_parity_test.go pins the blocked-reason routing
// vocabulary the hub and the relay share (hivecommons/hive#29651): the
// person-role table and the two routing regexes exist on both sides —
// blockedPersonRolePattern, blockedOnPersonRE and blockedOnItemRE here,
// BLOCKED_PERSON_ROLE, BLOCKED_ON_PERSON_RE and BLOCKED_ON_ITEM_RE in
// bin/contributor-relay.js — tied together until now only by "keep in sync"
// comments. relayRoutedToNeedsHuman predicts the relay's
// isPersonBlockedReason, so a vocabulary edit on one side alone mis-routes
// blocked reports: the hub's relay-path hold stops answering beside the same
// reports the relay holds, and the sweep double-asks during the label-lag
// window (hivecommons/hive#12376). Same pattern as TestWidgetRegistryMatchesJS
// pins the Go↔JS widget registry in skin/widgets_test.go.

const relaySourcePath = "../../../bin/contributor-relay.js"

var (
	relayPersonRoleRe  = regexp.MustCompile("const BLOCKED_PERSON_ROLE = String\\.raw`([^`]*)`;")
	relayPersonBlockRe = regexp.MustCompile(`(?s)const BLOCKED_ON_PERSON_RE = new RegExp\(\[(.*?)\]\.join\('\|'\), 'i'\);`)
	relayRawStringRe   = regexp.MustCompile("String\\.raw`([^`]*)`")
	relayItemRe        = regexp.MustCompile(`(?m)^const BLOCKED_ON_ITEM_RE = /(.*)/i;$`)
	relayPersonFnRe    = regexp.MustCompile(`(?s)function isPersonBlockedReason\((\w+)\) \{(.*?)\n\}`)
)

// relayBlockedReasonTables extracts the relay's blocked-reason tables from
// bin/contributor-relay.js: the person-role pattern, the person alternation
// (the String.raw alternatives joined with "|" and ${BLOCKED_PERSON_ROLE}
// spliced in) and the item pattern (with the regex-literal \/ escaping a
// RegExp string does not need).
func relayBlockedReasonTables(t *testing.T) (personRole, personAlt, item string) {
	t.Helper()
	raw, err := os.ReadFile(relaySourcePath)
	if err != nil {
		t.Fatalf("read bin/contributor-relay.js: %v (if the relay moved, re-point this test rather than deleting it)", err)
	}
	src := string(raw)

	m := relayPersonRoleRe.FindStringSubmatch(src)
	if m == nil {
		t.Fatal("BLOCKED_PERSON_ROLE not found in bin/contributor-relay.js")
	}
	personRole = m[1]

	block := relayPersonBlockRe.FindStringSubmatch(src)
	if block == nil {
		t.Fatal("BLOCKED_ON_PERSON_RE not found in bin/contributor-relay.js, or its alternation join or 'i' flag changed shape")
	}
	var alts []string
	for _, a := range relayRawStringRe.FindAllStringSubmatch(block[1], -1) {
		alts = append(alts, strings.ReplaceAll(a[1], "${BLOCKED_PERSON_ROLE}", personRole))
	}
	if len(alts) == 0 {
		t.Fatal("BLOCKED_ON_PERSON_RE has no String.raw alternatives in bin/contributor-relay.js")
	}
	personAlt = strings.Join(alts, "|")

	m = relayItemRe.FindStringSubmatch(src)
	if m == nil {
		t.Fatal("BLOCKED_ON_ITEM_RE not found in bin/contributor-relay.js, or its 'i' flag changed")
	}
	item = strings.ReplaceAll(m[1], `\/`, `/`)
	return personRole, personAlt, item
}

// TestBlockedReasonTablesMatchRelay fails when either copy of the blocked-reason
// routing vocabulary changes alone: the hub's person-role table, person
// alternation and item pattern must equal the relay's BLOCKED_PERSON_ROLE,
// BLOCKED_ON_PERSON_RE and BLOCKED_ON_ITEM_RE, normalizing the Go (?i) inline
// flag against the relay's 'i' flag and the outer (?:...) group that wraps the
// Go alternation.
func TestBlockedReasonTablesMatchRelay(t *testing.T) {
	jsRole, jsPersonAlt, jsItem := relayBlockedReasonTables(t)

	if jsRole != blockedPersonRolePattern {
		t.Errorf("person-role table drift: BLOCKED_PERSON_ROLE in bin/contributor-relay.js is\n\t%q\nblockedPersonRolePattern in src/pkg/dashboard/worker_finding_blocked_on.go is\n\t%q\nupdate both together, as the comments on each side say", jsRole, blockedPersonRolePattern)
	}
	if got, want := blockedOnPersonRE.String(), `(?i)(?:`+jsPersonAlt+`)`; got != want {
		t.Errorf("person routing regex drift: blockedOnPersonRE in src/pkg/dashboard/worker_finding_blocked_on.go is\n\t%q\nBLOCKED_ON_PERSON_RE in bin/contributor-relay.js assembles to\n\t%q\nupdate both together, as the comments on each side say", got, want)
	}
	if got, want := blockedOnItemRE.String(), `(?i)`+jsItem; got != want {
		t.Errorf("item routing regex drift: blockedOnItemRE in src/pkg/dashboard/worker_finding_blocked_on.go is\n\t%q\nBLOCKED_ON_ITEM_RE in bin/contributor-relay.js is\n\t%q\nupdate both together, as the comments on each side say", got, want)
	}
}

// TestRelayNeedsHumanRoutingCombination pins the routing shape both same-named
// predicates share, so the parity above cannot be undone by rewiring how the
// tables combine: the relay's isPersonBlockedReason — which
// relayRoutedToNeedsHuman predicts — must test the person table and NOT the
// item table on the same reason, with nothing else in between.
func TestRelayNeedsHumanRoutingCombination(t *testing.T) {
	raw, err := os.ReadFile(relaySourcePath)
	if err != nil {
		t.Fatalf("read bin/contributor-relay.js: %v", err)
	}
	m := relayPersonFnRe.FindStringSubmatch(string(raw))
	if m == nil {
		t.Fatal("isPersonBlockedReason not found in bin/contributor-relay.js")
	}
	reason, body := m[1], m[2]
	combination := "BLOCKED_ON_PERSON_RE.test(" + reason + ") && !BLOCKED_ON_ITEM_RE.test(" + reason + ")"
	if !strings.Contains(collapseRelayWhitespace(body), combination) {
		t.Errorf("the relay's isPersonBlockedReason in bin/contributor-relay.js no longer routes by %q; relayRoutedToNeedsHuman in src/pkg/dashboard/worker_finding_blocked_on.go predicts exactly that combination — update both together. Function body:\n%s", combination, body)
	}
}

// collapseRelayWhitespace squeezes runs of whitespace to single spaces so the
// combination check survives reformatting of the relay source.
func collapseRelayWhitespace(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

// TestRelayRoutedToNeedsHumanCombination pins the hub half of the prediction
// the parity test protects: the person table AND NOT the item table, so a
// reason that also names an item, upstream or release keeps the blocked label
// even when it names a person too.
func TestRelayRoutedToNeedsHumanCombination(t *testing.T) {
	for _, tc := range []struct {
		reason string
		want   bool
	}{
		{"a maintainer must restore the app install", true},
		{"manual approval needed before the change lands", true},
		{"waiting on myorg/repo#123", false},
		{"a maintainer must review the fix in myorg/repo#123", false},
		{"waiting on the upstream release", false},
		{"", false},
	} {
		if got := relayRoutedToNeedsHuman(tc.reason); got != tc.want {
			t.Errorf("relayRoutedToNeedsHuman(%q) = %v, want %v", tc.reason, got, tc.want)
		}
	}
}
