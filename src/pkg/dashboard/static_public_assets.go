package dashboard

import (
	"io/fs"
	"strings"
)

// staticPrivatePaths lists the embedded static files that stay behind the
// dashboard auth gate on purpose. Every OTHER file embedded under static/ is
// presentation the served page loads as a subresource, and a subresource
// cannot present credentials: a <script> or <link> tag has no way to send the
// dashboard token a self-hosted browser keeps in localStorage (see
// isPublicPath in server.go, hivecommons/hive#29627).
//
//   - /index.html is the dashboard SPA shell, served by the dedicated
//     ETag/gzip handlers (webstatic.IndexDocument). The Node gateway serves
//     its own copy, so it never needs to be public — and must not be: the
//     shell IS the dashboard, not a presentation fragment.
//   - /design-system.html is the unlinked design-system preview, private on
//     purpose (#29627 "Keep in mind").
//
// The set is pinned by TestProxyPublicAssetsMatchEmbeddedPublicAllowlist, so
// growing it is a review-visible decision rather than a silent bypass of the
// every-embedded-asset-is-public walk.
var staticPrivatePaths = map[string]bool{
	"/index.html":         true,
	"/design-system.html": true,
}

// isEmbeddedStaticAssetPath reports whether path names an embedded static
// FILE the dashboard page loads as a subresource (stylesheet, script, icon)
// rather than one of the private files in staticPrivatePaths. Such files are
// presentation only: they carry no API data, session material or
// configuration, exactly like /tokens.css and /components.css.
func isEmbeddedStaticAssetPath(path string) bool {
	if !strings.HasPrefix(path, "/") || strings.Contains(path, "..") {
		return false
	}
	if staticPrivatePaths[path] {
		return false
	}
	info, err := fs.Stat(staticFS, "static"+path)
	return err == nil && !info.IsDir()
}
