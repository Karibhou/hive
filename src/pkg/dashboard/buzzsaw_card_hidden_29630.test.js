'use strict';

// The Buzzsaw CI card on a hive that never set HIVE_BUZZSAW_URL (hivecommons/
// hive#29630). The card element starts hidden in the HTML so nothing flashes
// while the first reading loads; renderBuzzsawPanel keeps it hidden only for
// an unset URL. A URL that is set but invalid, and every other state, still
// shows the card. Run: node --test src/pkg/dashboard/buzzsaw_card_hidden_29630.test.js
const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

const html = fs.readFileSync(path.join(__dirname, 'static', 'index.html'), 'utf8');

// One top-level function, by brace matching (the dashboard_stays_put pattern).
function fnSrc(name) {
  const begin = html.indexOf('function ' + name + '(');
  assert.ok(begin >= 0, name + ' not found in index.html');
  let depth = 0;
  for (let i = html.indexOf('{', begin); i < html.length; i++) {
    if (html[i] === '{') depth++;
    else if (html[i] === '}' && --depth === 0) return html.slice(begin, i + 1);
  }
  throw new Error(name + ' is not closed');
}

const BZ_SRC = [
  'const BZ_SINK_BAR_MAX_PCT = 100;',
  'const BZ_SPARK_W = 120, BZ_SPARK_H = 28, BZ_SPARK_PAD = 3, BZ_SPARK_MIN_POINTS = 2;',
  'const BZ_FLAT_THRESHOLD = 0.05;',
  ['bzEsc', 'bzNum', 'bzSafeURL', 'bzPoints', 'bzTrend', 'bzSpark', 'bzTile', 'bzPace', 'bzSinks', 'bzCards', 'renderBuzzsawPanel'].map(fnSrc).join('\n'),
].join('\n');

// The smallest element renderBuzzsawPanel touches: innerHTML, hidden and the
// two width/label passes over [data-bz-w] / [data-bz-l].
function cardEl() {
  return { hidden: false, innerHTML: '', querySelectorAll: () => [] };
}

function render() {
  const el = cardEl();
  const window = {};
  const document = { getElementById: () => el };
  const fn = new Function('window', 'document', BZ_SRC + '\nreturn renderBuzzsawPanel;')(window, document);
  return { el, fn };
}

test('the card element starts hidden in the HTML, so an unset URL never flashes a card', () => {
  const line = html.split('\n').find(l => l.includes('id="buzzsaw-card"'));
  assert.ok(line, 'buzzsaw-card not found in index.html');
  assert.match(line, /\shidden\b/, 'the buzzsaw card must ship hidden; renderBuzzsawPanel reveals it');
});

test('an unset URL keeps the card hidden and empty', () => {
  const { el, fn } = render();
  el.innerHTML = '<div class="bz-head"><strong>Buzzsaw CI</strong></div>'; // a stale card from a URL that was just unset
  fn({ enabled: false, state: 'disabled', message: 'Buzzsaw is not configured. Set HIVE_BUZZSAW_URL to the base URL of a running `buzzsaw serve` to show CI merge rate, cost per merged PR and recommendations here.' });
  assert.equal(el.hidden, true, 'no card on a hive that does not use Buzzsaw');
  assert.equal(el.innerHTML, '', 'the hidden card keeps no stale content');
});

test('a set-but-invalid URL still shows the card with what to fix', () => {
  const { el, fn } = render();
  fn({ enabled: false, configured: true, state: 'disabled', message: 'HIVE_BUZZSAW_URL must be an http or https URL. The Buzzsaw panel stays off until it is fixed.' });
  assert.equal(el.hidden, false);
  assert.match(el.innerHTML, /Buzzsaw CI/);
  assert.match(el.innerHTML, /must be an http or https URL/);
});

test('loading and unreachable still show the card', () => {
  const { el, fn } = render();
  fn({ enabled: true, state: 'loading', message: 'Reading Buzzsaw. The first reading can take a few minutes.' });
  assert.equal(el.hidden, false);
  assert.match(el.innerHTML, /Reading Buzzsaw/);
  fn({ enabled: true, state: 'unreachable', message: 'Buzzsaw is not reachable: connection failed. The panel will try again in 10m0s.' });
  assert.equal(el.hidden, false);
  assert.match(el.innerHTML, /not reachable/);
  // The fetch-failure fallback shape (enabled false, no configured flag) shows too.
  fn({ enabled: false, state: 'unreachable', message: 'The dashboard could not read the Buzzsaw panel. It will try again later.' });
  assert.equal(el.hidden, false);
  assert.match(el.innerHTML, /could not read the Buzzsaw panel/);
});

test('a working Buzzsaw shows the normal card', () => {
  const { el, fn } = render();
  fn({
    enabled: true, state: 'ready', fetched_at: '2027-01-02T12:00:00Z',
    panel: {
      repo: 'hivecommons/hive', branch: 'v6', window_hours: 24, merges_per_hr: 3,
      minutes_per_merged_pr: { p50: 10, p90: 20 }, minutes_per_merged_pr_mean: 12,
      merged_prs: 5, heads: 6, heads_per_merged_pr: 1.2,
      queue_seconds: { p50: 5, p90: 9 }, queue_seconds_n: 12,
      pace: { peak_per_hr: 86, avg_per_hr: 28.5 },
      sinks: [{ kind: 'job', name: 'build', minutes_per_head: 3 }],
      recommendations: [{ id: 'r1', title: 'T', size: 'S', est_minutes_saved_per_head: { value: 2, label: 'estimate' }, evidence_summary: 'e' }],
    },
  });
  assert.equal(el.hidden, false);
  assert.match(el.innerHTML, /Buzzsaw CI/);
  assert.match(el.innerHTML, /Minutes per merged PR/);
  assert.match(el.innerHTML, /Top minute sinks per head/);
});
