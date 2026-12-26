package dashboard

import (
	"encoding/json"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// One person can run many relays. Opening the agent pane on one of their cards
// must not open it on every other card of theirs at the next fleet poll.
func TestOpsPanelOpensOnOneRelayOnly(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node is required")
	}
	body := opsPageBody(t)
	script := paneDOM + `
function ccPaneSelectionActive() { return false; }
function ccPaneScrollsRead() { return {}; }
function ccPaneScrollsRestore() {}
` + jsFunc(t, body, "esc") + "\n" +
		jsSnippet(t, body, "var ccOpenPanes={};", "\n") +
		jsFunc(t, body, "clankerPaneBlock") + "\n" +
		jsSnippet(t, body, "onEl('clanker-list','toggle',", "},true);") + "\n" +
		jsFunc(t, body, "ccPersonName") + "\n" +
		jsFunc(t, body, "clankerBodySections") + "\n" +
		jsFunc(t, body, "clankerCardHTML") + "\n" +
		jsFunc(t, body, "renderClankers") + `
const two = () => [Object.assign(card('x')[0], {relay_key: 'k1'}), Object.assign(card('y')[0], {relay_key: 'k2'})];
renderClankers(two());
toggle(true);
renderClankers(two());
console.log('open panes: ' + nodes.map(n => n.open ? 'open' : 'closed').join(','));
`
	out, err := exec.Command("node", "-e", script).CombinedOutput()
	if err != nil {
		t.Fatalf("rendering two relays in node: %v\n%s", err, out)
	}
	if got, want := strings.TrimSpace(string(out)), "open panes: open,closed"; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

// Each relay row carries its own key, and the key is not the connection ID.
func TestFleetRelayKeyIsPerConnection(t *testing.T) {
	hub, _ := covK2Hub(t)
	now := time.Now()
	fixConn(hub, "alice", nil, now)
	fixConn(hub, "alice", nil, now.Add(-time.Second))

	raw, err := json.Marshal(hub.FleetSnapshot())
	if err != nil {
		t.Fatalf("encoding the fleet: %v", err)
	}
	var snap struct {
		Clankers []map[string]any `json:"clankers"`
	}
	if err := json.Unmarshal(raw, &snap); err != nil {
		t.Fatalf("decoding the fleet: %v", err)
	}
	if len(snap.Clankers) != 2 {
		t.Fatalf("got %d relays, want 2", len(snap.Clankers))
	}
	a, _ := snap.Clankers[0]["relay_key"].(string)
	b, _ := snap.Clankers[1]["relay_key"].(string)
	if a == "" || b == "" || a == b {
		t.Fatalf("relay keys %q and %q, want two different non-empty keys", a, b)
	}
	if strings.Contains(string(raw), "conn-alice-") {
		t.Fatal("the fleet snapshot contains a raw connection ID")
	}
}
