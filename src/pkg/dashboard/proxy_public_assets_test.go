package dashboard

import (
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestProxyPublicAssetsMatchEmbeddedPublicAllowlist pins both directions of
// the contract between the Node gateway's public-asset list
// (src/proxy/dashboard_public_assets.json) and the embedded dashboard static
// files (hivecommons/hive#29627):
//
//   - every listed path is public in isPublicPath and embedded in staticFS,
//     so the gateway can forward it and the Go API serves it without a
//     session;
//   - every embedded static file EXCEPT the private-on-purpose set is
//     listed, so the gateway never 404s a subresource the page loads. The
//     old walk skipped whatever isPublicPath called private, so a new file
//     in NEITHER list passed silently — that is how the Flow panel, the
//     work-flow chart, Hive News and Meetings styling and the iOS icon all
//     broke on self-hosted hives at once;
//   - every listed path is referenced by the served page (the index
//     document, the scripts it loads, or the contribute landing page), so
//     the list cannot accumulate stale entries;
//   - the page subresources the Go API serves from handlers rather than the
//     embedded FS (the branding sheet, the Ask panel component) are public
//     too, since the gateway forwards them on dedicated routes.
func TestProxyPublicAssetsMatchEmbeddedPublicAllowlist(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "proxy", "dashboard_public_assets.json"))
	if err != nil {
		t.Fatalf("reading proxy public asset list: %v", err)
	}
	var proxyAssets []string
	if err := json.Unmarshal(raw, &proxyAssets); err != nil {
		t.Fatalf("parsing proxy public asset list: %v", err)
	}
	if len(proxyAssets) == 0 {
		t.Fatal("proxy public asset list is empty")
	}

	proxySet := map[string]bool{}
	for _, p := range proxyAssets {
		if !strings.HasPrefix(p, "/") {
			t.Fatalf("proxy asset path %q must be absolute", p)
		}
		if strings.ContainsAny(p, "?#") {
			t.Fatalf("proxy asset path %q must not include query or fragment", p)
		}
		if proxySet[p] {
			t.Fatalf("proxy asset path %q is duplicated", p)
		}
		proxySet[p] = true
		if !isPublicPath(p) {
			t.Fatalf("proxy asset path %q is not public in dashboard allowlist", p)
		}
		if _, err := fs.Stat(staticFS, "static"+p); err != nil {
			t.Fatalf("proxy asset path %q is not embedded in dashboard static FS: %v", p, err)
		}
	}

	// The private-on-purpose set is pinned here so growing it is a
	// review-visible decision, not a silent bypass of the walk below.
	wantPrivate := map[string]bool{"/index.html": true, "/design-system.html": true}
	for p := range staticPrivatePaths {
		if !wantPrivate[p] {
			t.Errorf("staticPrivatePaths entry %q is not one of the known private-on-purpose files; every other embedded file must stay public and listed", p)
		}
	}
	for p := range wantPrivate {
		if !staticPrivatePaths[p] {
			t.Errorf("private-on-purpose static file %q is missing from staticPrivatePaths", p)
		}
		if isPublicPath(p) {
			t.Errorf("private-on-purpose static file %q is public", p)
		}
	}

	// What the page asks for: the served index document plus the scripts it
	// loads (/work-flow.js fetches /flow-charts.js, for example) and the
	// contribute landing page's asset links. A listed path no page references
	// is a stale entry.
	var page strings.Builder
	page.WriteString(contributeDashboardAssetLinksHTML)
	if err := fs.WalkDir(staticFS, "static", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		routePath := "/" + strings.TrimPrefix(p, "static/")
		if routePath == "/index.html" || strings.HasSuffix(routePath, ".js") {
			raw, err := staticFS.ReadFile(p)
			if err != nil {
				return err
			}
			page.Write(raw)
		}
		if staticPrivatePaths[routePath] {
			return nil
		}
		if !isPublicPath(routePath) {
			t.Errorf("embedded dashboard asset %q is private, but the page loads it as a subresource and a subresource cannot present the dashboard token: make it public (it is presentation-only) or add it to staticPrivatePaths on purpose", routePath)
			return nil
		}
		if !proxySet[routePath] {
			t.Errorf("embedded public dashboard asset %q is missing from proxy/dashboard_public_assets.json, so the Node gateway answers 404 for it", routePath)
		}
		return nil
	}); err != nil {
		t.Fatalf("walking dashboard static FS: %v", err)
	}
	pageText := page.String()
	for _, p := range proxyAssets {
		if !strings.Contains(pageText, `"`+p+`"`) && !strings.Contains(pageText, `'`+p+`'`) {
			t.Errorf("proxy asset path %q is referenced by no page source (index.html, its scripts, or the contribute landing page)", p)
		}
	}

	// Page subresources the Go API serves from handlers rather than the
	// embedded FS. The gateway forwards each of these on a dedicated route
	// beside the dashboard_public_assets.json list (see src/proxy/server.js),
	// so the Go side must keep them public or that route 401s/redirects to
	// the sign-in page instead of the asset.
	for _, p := range []string{"/branding/custom.css", "/ask-panel.js", "/ask-panel.css"} {
		if !isPublicPath(p) {
			t.Errorf("page subresource %q is forwarded by a dedicated gateway route but is not public in the dashboard allowlist", p)
		}
	}
}
