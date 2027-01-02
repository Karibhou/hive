// mobile-shots points the dashboard's production stylesheet links at the
// checked-in sidecars. A slow runner must not fail that step (#29669); a page
// that really lacks a link still must.
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const { pathToFileURL } = require('node:url');

const helperURL = pathToFileURL(path.join(__dirname, '../../scripts/fixtures/dashboard-browser-readiness.mjs')).href;
const sheets = ['tokens.css', 'components.css'].map(name => ({ name, url: 'file:///repo/' + name }));

function link(href, { fails = false } = {}) {
  const el = { onload: null, onerror: null };
  let current = href;
  Object.defineProperty(el, 'href', {
    get: () => current,
    set: value => { current = value; queueMicrotask(() => (fails ? el.onerror : el.onload)?.()); },
  });
  return el;
}

// One page as the harness's evaluate sees it; `pages` is what each look finds.
function browser(pages) {
  let looks = 0;
  const evaluate = async expression => {
    const page = pages[Math.min(looks++, pages.length - 1)];
    if (page.destroyed) throw new Error('Execution context was destroyed.');
    const links = page.links || [];
    const context = {
      window: { __hiveShotsReplacedDocument: page.stale },
      document: {
        readyState: page.readyState,
        querySelector: selector => links.find(l => selector === 'link[href="' + l.href + '"]') || null,
      },
    };
    return vm.runInNewContext(expression, context);
  };
  return { evaluate, looks: () => looks };
}
const noSleep = async () => {};

test('a page slow to replace the previous one and to parse is waited for, not failed', async () => {
  const { loadProductionStylesheets } = await import(helperURL);
  const fresh = [link('/tokens.css'), link('/components.css')];
  const page = browser([
    // The previous page, whose links already point at the sidecars.
    { stale: true, readyState: 'complete', links: [link('file:///repo/tokens.css'), link('file:///repo/components.css')] },
    { destroyed: true },
    { readyState: 'loading', links: [] },
    { readyState: 'loading', links: [fresh[0]] },
    { readyState: 'interactive', links: fresh },
  ]);
  const result = await loadProductionStylesheets(page.evaluate, { sheets, sleep: noSleep });
  assert.deepEqual([...result.loaded], ['tokens.css', 'components.css']);
  assert.equal(page.looks(), 5);
  assert.deepEqual(fresh.map(l => l.href), ['file:///repo/tokens.css', 'file:///repo/components.css']);
});

test('a parsed page without the stylesheet link still fails, on the first look', async () => {
  const { loadProductionStylesheets } = await import(helperURL);
  for (const readyState of ['interactive', 'complete']) {
    const page = browser([{ readyState, links: [link('/components.css')] }]);
    await assert.rejects(loadProductionStylesheets(page.evaluate, { sheets, sleep: noSleep }), /Missing production stylesheet tokens\.css/);
    assert.equal(page.looks(), 1);
  }
  const broken = browser([{ readyState: 'complete', links: [link('/tokens.css', { fails: true }), link('/components.css')] }]);
  await assert.rejects(loadProductionStylesheets(broken.evaluate, { sheets, sleep: noSleep }), /Cannot load production stylesheet tokens\.css/);
});

test('a page that never arrives fails at a deadline, and other evaluate errors are not swallowed', async () => {
  const { loadProductionStylesheets } = await import(helperURL);
  let clock = 0;
  const page = browser([{ stale: true, readyState: 'complete' }]);
  await assert.rejects(loadProductionStylesheets(page.evaluate, {
    sheets, timeoutMs: 1000, pollMs: 100, now: () => clock, sleep: async ms => { clock += ms; },
  }), /did not finish loading within 1000ms \(previous document still shown\)/);
  assert.equal(page.looks(), 11);
  await assert.rejects(loadProductionStylesheets(async () => { throw new Error('boom'); }, { sheets, sleep: noSleep }), /boom/);
});

test('mobile-shots marks the page it leaves and waits for the new one before swapping stylesheets', async () => {
  const { swapProductionStylesheets } = await import(helperURL);
  assert.throws(() => swapProductionStylesheets(), /dedicated preview/);
  const harness = fs.readFileSync(path.join(__dirname, '../../scripts/dashboard-mobile-shots.mjs'), 'utf8');
  const load = harness.slice(harness.indexOf('const loadDashboard = async'), harness.indexOf('for (const vp of viewports)'));
  const mark = load.indexOf('window.__hiveShotsReplacedDocument = true');
  assert.ok(mark >= 0 && mark < load.indexOf("send('Page.navigate'"), 'the previous document is marked before navigating');
  assert.match(load, /await loadProductionStylesheets\(evaluate, \{/);
  assert.doesNotMatch(load, /Missing production stylesheet/, 'the one-look check is not kept inline');
});
