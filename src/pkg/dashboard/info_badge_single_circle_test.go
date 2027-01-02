package dashboard

import (
	"regexp"
	"strings"
	"testing"
)

// The .config-info and .ev-info badges draw their own round border, so their
// text must be a plain character ("i", "?", a chevron): the badge centres on
// the text's line box, not on the circle inside the glyph, so a character that
// carries its own circle (ⓘ) renders as a circle inside the border, offset by
// whatever the font supplying the glyph does to its em box — off centre in
// most fonts, and never fixable with CSS centring alone (#29628). The "?"
// section help marks never had the problem; this pins the "i" marks.
func TestInfoBadgeMarkIsOneCircle(t *testing.T) {
	html := indexHTML(t)
	badgeStart := regexp.MustCompile(`class="[^"]*\b(?:config-info|ev-info)\b[^"]*"[^>]*>`)
	for _, loc := range badgeStart.FindAllStringIndex(html, -1) {
		if strings.HasPrefix(html[loc[1]:], "ⓘ") {
			t.Errorf("index.html:%d: info badge text starts with ⓘ, which draws a second circle inside the badge border and sits off centre — use a plain character", loc[0])
		}
	}
	// The Delivery SLA marks from #29628 render through prtSLAInfoHTML; their
	// badge is the single-circle form, a plain "i" in the .config-info border.
	if !strings.Contains(html, `details">i<span id="${esc(id)}" class="config-tooltip" role="tooltip">${esc(tip)}</span></span>`) {
		t.Error("index.html is missing the prtSLAInfoHTML badge template with its single-circle mark (plain i)")
	}
}
