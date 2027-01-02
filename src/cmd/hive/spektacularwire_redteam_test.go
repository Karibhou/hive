package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hivecommons/hive/pkg/dashboard"
)

// Red-team pin, surface S02 (credentials and tokens).
//
// spektacularCloneAuth hands a minted GitHub App installation token to git
// through a one-shot credential-store file written beside the shared clone
// (src/cmd/hive/spektacularwire.go). A spektacular stage runs untrusted
// run-repo content as the same uid as the executor, so the things keeping
// that token away from a hostile stage are exactly the four this test pins:
//
//   - the credential file is owner-only (0600) for as long as it exists;
//   - git's argv carries only the file path, never the token itself
//     (audit F5, CWE-214: argv is world-readable via /proc/<pid>/cmdline);
//   - the credential-store line is scoped to the github.com origin with the
//     x-access-token username, so the helper answers for no other host and
//     the token cannot be replayed elsewhere through this file;
//   - the cleanup func removes the file, leaving nothing behind.
//
// The crash case (a kill between mint and cleanup) is bounded separately by
// SpekHubExecutor.sweepStaleCloneCredentials, whose one-hour age matches the
// installation-token lifetime; that sweep is pinned in
// spek_hub_executor_test.go. Before this file, no test pinned any on-disk
// property of this credential writer: the user-session writer is checked for
// leftovers in usersession_workspace_test.go and the pushbroker line shape
// in forge_remote_test.go, but TestLazySpektacularCloneAuthResolvesMinterPerLaunch
// covered only minter resolution here.
func TestSpekHubCloneCredentialFileIsOwnerOnlyScopedAndRemoved(t *testing.T) {
	dir := t.TempDir()
	const token = "spek-redteam-token"
	auth := spektacularCloneAuth(stubCloneMinter{token: token})

	args, _, cleanup, err := auth(context.Background(), "owner/repo", dir)
	if err != nil {
		t.Fatalf("spektacularCloneAuth: %v", err)
	}
	defer cleanup()

	files, err := filepath.Glob(filepath.Join(dir, dashboard.SpekHubCloneCredentialFilePrefix+"*"))
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 1 {
		t.Fatalf("credential files under %s: %v, want exactly one", dir, files)
	}
	cred := files[0]

	info, err := os.Stat(cred)
	if err != nil {
		t.Fatal(err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Fatalf("credential file mode is %o, want 0600 (owner-only)", perm)
	}

	body, err := os.ReadFile(cred)
	if err != nil {
		t.Fatal(err)
	}
	// git credential-store answers only for the exact scheme, user info and
	// host in the line, so the line must stay a single github.com-scoped
	// entry: no second line, no other host, no path.
	if line := string(body); line != "https://x-access-token:"+token+"@github.com\n" {
		t.Fatalf("credential line is not the github.com-scoped store line: %q", line)
	}

	// Audit F5: the minted token must never appear in git's argv, which any
	// uid on the box can read from /proc/<pid>/cmdline while the clone runs.
	for _, arg := range args {
		if strings.Contains(arg, token) {
			t.Fatalf("minted token reached git argv: %q", arg)
		}
	}
	if len(args) != 2 || args[0] != "-c" || !strings.HasPrefix(args[1], "credential.helper=store --file=") {
		t.Fatalf("git args are not the scoped credential-store helper: %v", args)
	}
	if !strings.HasSuffix(args[1], cred) {
		t.Fatalf("credential helper names another file: %q", args[1])
	}

	cleanup()
	if _, err := os.Stat(cred); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("credential file survived cleanup: %v", err)
	}
	left, err := filepath.Glob(filepath.Join(dir, dashboard.SpekHubCloneCredentialFilePrefix+"*"))
	if err != nil {
		t.Fatal(err)
	}
	if len(left) != 0 {
		t.Fatalf("credential files left behind: %v", left)
	}
}
