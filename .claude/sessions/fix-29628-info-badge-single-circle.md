# Session: fix/29628-info-badge-single-circle (issue #29628)

Dashboard info badges drew two circles — the `.config-info`/`.ev-info` round
border plus the circle inside the `ⓘ` glyph — and the inner one sat off centre
because the badge centres on the text's line box, not the glyph's circle, and
the offset varies with the font supplying `ⓘ`.

Decision taken on the issue's open design point (two centred circles vs one
circle with a plain mark): one circle with a plain `i`, matching the `?`
section help marks that never had the problem. CSS centring cannot guarantee a
centred inner circle "whichever font the browser uses" (the issue's own
expected behavior), so the two-circle option fails the acceptance criteria.

Changed the badge text in throughput.js (prtSLAInfoHTML, the Delivery SLA
heading and five cards), overview.js (coverage + partition tiles), debug-logs.js
(GitHub API budget), nous.js (baseline + principles), evidence.js (.ev-info
explainer buttons); regenerated static/index.html with
`go run ./pkg/dashboard/webstatic/gen`. Tooltips, aria-labels, keyboard focus
and click wiring untouched; `?` marks untouched.

Tests: updated the pinned markup in nous_multi_experiment_ui_test.go and
evidence_card_ui_test.go; added info_badge_single_circle_test.go, which fails
on any `.config-info`/`.ev-info` badge whose text is `ⓘ` and pins the
prtSLAInfoHTML single-circle template.

Same pattern observed but out of this issue's named scope (left alone):
the agent pause badge (`ℹ️` in `.config-info pause-info`,
agent-detail.js:673), the hub fleet dashboard's `.evidence-info` buttons
(`ⓘ`, src/pkg/hub/assets/dashboard.html), and the border-less `.info-btn`
glyphs on the contribute page.
