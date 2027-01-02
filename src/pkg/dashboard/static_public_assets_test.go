package dashboard

import (
	"io/fs"
	"net/http"
	"testing"

	"github.com/hivecommons/hive/pkg/dashboard/webstatic"
)

// The embedded dashboard subresources (scripts, stylesheets, icons) must be
// reachable WITHOUT a session, exactly like /tokens.css, /components.css and
// the PWA manifest (see branding_manifest_public_test.go): a <script> or
// <link> tag cannot present the dashboard token a self-hosted browser keeps
// in localStorage, so behind the auth gate the fetch is answered by the
// sign-in page and the panel never loads — and through the Node gateway the
// path 404s before it even reaches the Go API (hivecommons/hive#29627).
// These tests run the real routing stack (authenticate around the registered
// mux, the same "GET /" file server Start() registers) with an auth boundary
// present, so a regression to an auth-gated answer fails here instead of in a
// customer's browser console.

// staticAssetsServer returns a server whose static routes are registered like
// Start() registers them, wrapped in the real authenticate middleware, with a
// dashboard auth token set so an auth boundary genuinely exists: a path that
// is not public would 401, not silently pass.
func staticAssetsServer(t *testing.T) http.Handler {
	t.Helper()
	s := newTestServer()
	s.authToken = "test-token-boundary"
	s.RegisterAPI(testDeps(t))
	staticContent, err := fs.Sub(staticFS, "static")
	if err != nil {
		t.Fatalf("loading embedded static files: %v", err)
	}
	s.mux.Handle("GET /", webstatic.FileServer(staticContent))
	return s.authenticate(s.mux)
}

// Every embedded subresource the dashboard page asks for is served to an
// anonymous caller with the content type the browser needs to apply it.
func TestEmbeddedStaticAssetsReachableWithoutSession(t *testing.T) {
	h := staticAssetsServer(t)
	for _, tc := range []struct{ path, contentType string }{
		{"/flow-panel.js", "text/javascript; charset=utf-8"},
		{"/flow-panel.css", "text/css; charset=utf-8"},
		{"/work-flow.js", "text/javascript; charset=utf-8"},
		{"/work-flow.css", "text/css; charset=utf-8"},
		{"/flow-charts.js", "text/javascript; charset=utf-8"},
		{"/hive-news.css", "text/css; charset=utf-8"},
		{"/meetings.css", "text/css; charset=utf-8"},
		{"/apple-touch-icon.png", "image/png"},
		{"/ios-widget/hive-widget.js", "text/javascript; charset=utf-8"},
	} {
		w := getNoSession(h, tc.path)
		if w.Code != http.StatusOK {
			t.Errorf("anonymous GET %s: got %d, want 200 (body: %s)", tc.path, w.Code, w.Body.String())
			continue
		}
		if ct := w.Header().Get("Content-Type"); ct != tc.contentType {
			t.Errorf("%s Content-Type = %q, want %q", tc.path, ct, tc.contentType)
		}
	}
}

// The Ask panel component is handler-served rather than embedded, but the
// page asks for it the same way once Ask is on: the path must be public or
// the gateway's dedicated route is answered by the auth gate (a 401 sign-in
// page the browser cannot run as a script) instead of the handler. With Ask
// off — this test's configuration — the handler's own answer is a plain 404,
// which is what the page's error path expects; the assertion is that the
// anonymous request reaches the handler at all.
func TestAskPanelAssetsPublicPathGate(t *testing.T) {
	if !isPublicPath("/ask-panel.js") || !isPublicPath("/ask-panel.css") {
		t.Fatal("ask panel asset paths must be public: the page loads them as subresources when Ask is on")
	}
	h := staticAssetsServer(t)
	for _, p := range []string{"/ask-panel.js", "/ask-panel.css"} {
		w := getNoSession(h, p)
		if w.Code != http.StatusNotFound {
			t.Errorf("anonymous GET %s with Ask off: got %d, want the handler's 404 (a 401 would mean the auth gate, not the handler, answered)", p, w.Code)
		}
	}
}

// The private-on-purpose embedded files keep requiring a session through the
// same stack, proving the test above passes because the assets are public,
// not because the auth boundary is absent (#29627 "Keep in mind").
func TestDesignSystemHTMLStillRequiresAuth(t *testing.T) {
	if isPublicPath("/design-system.html") {
		t.Fatal("isPublicPath(\"/design-system.html\") = true, want false")
	}
	h := staticAssetsServer(t)
	w := getNoSession(h, "/design-system.html")
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous GET /design-system.html: got %d, want 401 (body: %s)", w.Code, w.Body.String())
	}
}
