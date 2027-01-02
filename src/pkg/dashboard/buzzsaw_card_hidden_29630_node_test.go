package dashboard

import (
	"os/exec"
	"testing"
)

// TestBuzzsawCardHidden runs the browser-side suite for hiding the Buzzsaw CI
// card on hives that do not use Buzzsaw (hivecommons/hive#29630): an unset
// HIVE_BUZZSAW_URL keeps the card out of the page — it ships hidden in the
// HTML so nothing flashes while the first reading loads — while a set-but-
// invalid URL and every other state still show it.
func TestBuzzsawCardHidden(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not on PATH — Buzzsaw card hiding not executed")
	}
	if out, err := exec.Command(node, "--test", "buzzsaw_card_hidden_29630.test.js").CombinedOutput(); err != nil {
		t.Fatalf("Buzzsaw card hiding suite failed: %v\n%s", err, out)
	}
}
