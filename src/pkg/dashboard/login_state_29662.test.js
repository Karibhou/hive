// The setup page's Sign in button, and what the dashboard says about a login
// it knows nothing about (hivecommons/hive#29662). Executes the shipped
// static-src functions in a vm: no browser, no server.
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');

const read = rel => fs.readFileSync(path.join(__dirname, 'static-src', rel), 'utf8');
function fn(file, name) {
  const src = read('js/' + file + '.js');
  const found = new RegExp('^    (?:async )?function ' + name + '\\(', 'm').exec(src);
  assert.ok(found, name);
  const end = src.indexOf('\n    }\n', found.index);
  assert.ok(end !== -1, name + ' end');
  return src.slice(found.index, end + 6);
}
const LOGIN_FUNCTIONS = ['claudeLoginButtonHtml', '_agentNeedsLogin', 'agentProviderFleetLoggedIn', 'agentLoginState', 'agentLoginControlHtml']
  .map(name => fn('agent-cards', name)).join('\n');

// What /api/status says about a paused Claude agent nobody signed in for.
const UNKNOWN = { name: 'brainstorm', cli: 'claude', enabled: true, state: 'paused', paused: true, needsLogin: false, authKnown: false, authAvailable: false };

function loginContext(status) {
  const ctx = vm.createContext({
    window: { _lastStatus: status || {} },
    esc: value => String(value),
    agentOutOfQuotaShown: () => false,
  });
  vm.runInContext("const CLAUDE_FLEET_SIGNIN_LABEL = 'Sign in Claude for all agents', CLAUDE_FLEET_SIGNIN_HELP = 'help';\n" +
    LOGIN_FUNCTIONS + '\n' + fn('sections', 'agentCollapsedAuthInfo'), ctx);
  return ctx;
}

test('an unknown login is never shown as logged in', () => {
  const ctx = loginContext();
  for (const cli of ['claude', 'copilot', 'gemini']) {
    const agent = { ...UNKNOWN, cli };
    assert.equal(ctx.agentLoginState(agent), 'unknown', cli);
    for (const isDown of [undefined, false]) {
      assert.doesNotMatch(ctx.agentLoginControlHtml(agent, isDown), /logged in/, cli);
    }
  }
  assert.match(ctx.agentLoginControlHtml(UNKNOWN), /data-action="loginAgent"[^>]*>.*Sign in Claude for all agents/);
  assert.match(ctx.agentLoginControlHtml({ ...UNKNOWN, cli: 'gemini' }), /login unknown/);
});

test('an unknown login on a tile is neutral, not signed in and not down', () => {
  const ctx = loginContext();
  const auth = ctx.agentCollapsedAuthInfo(UNKNOWN, false);
  assert.equal(auth.label, 'login unknown');
  assert.equal(auth.status, 'neutral');
  assert.equal(auth.needsLogin, false);
  // The probe found no credential, but a paused agent is not down.
  const paused = ctx.agentCollapsedAuthInfo({ ...UNKNOWN, cli: 'copilot', authKnown: true }, false);
  assert.equal(paused.label, 'not logged in');
  assert.equal(paused.status, 'neutral');
  assert.equal(paused.needsLogin, false);
});

test('positive evidence still shows as logged in', () => {
  const plain = loginContext();
  assert.match(plain.agentLoginControlHtml({ ...UNKNOWN, state: 'running', paused: false }), /✓ logged in/);
  assert.match(plain.agentLoginControlHtml({ ...UNKNOWN, authKnown: true, authAvailable: true }), /✓ logged in/);
  const signedIn = loginContext({ ownerProviderLogins: ['claude'] });
  assert.match(signedIn.agentLoginControlHtml(UNKNOWN), /✓ logged in/);
  assert.equal(signedIn.agentCollapsedAuthInfo(UNKNOWN, false).label, 'authenticated');
  // A login prompt on the agent's own terminal outranks all of it.
  assert.equal(signedIn.agentLoginState({ ...UNKNOWN, needsLogin: true }), 'needed');
});

function welcomeContext(agents, gated) {
  const calls = [];
  const ctx = vm.createContext({
    document: { getElementById: () => null },
    window: { _lastStatus: { agents }, hiveOnboardingGateActive: gated },
    console,
    localStorage: { getItem: () => null, setItem() {} },
    fetch: () => Promise.resolve({ ok: false, json: async () => ({ role: 'read' }) }),
    setTimeout, clearTimeout,
    dashboardScheduleWork: () => Promise.resolve(),
    dashboardSetInterval: () => 0,
    checkGHAuth() {},
    GH_AUTH_CHECK_INTERVAL_MS: 60000,
    initNPSSurvey() {},
    SINGLE_OPTION_BACKENDS: ['bob'],
    GOVERNOR_BOB_TAB: 'Bob',
    modelsForBackend: () => [],
    isAutoModelSentinel: () => false,
    isInferenceBackendName: name => name === 'vllm',
    esc: value => String(value),
    showToast: () => calls.push(['toast']),
    ocSelectAgent: name => calls.push(['panel', name]),
    loginAgent: (name, cli) => calls.push(['login', name, cli]),
    openTerminal: name => calls.push(['terminal', name]),
    openConfigDialog: (type, agent, tab) => calls.push(['settings', type, agent, tab]),
  });
  vm.runInContext(LOGIN_FUNCTIONS + '\n' + read('js/welcome.js'), ctx);
  return { ctx, calls };
}

test('Sign in on the setup page starts the sign-in of the provider the agents use', () => {
  const cases = [
    [[UNKNOWN], [['login', 'brainstorm', 'claude']]],
    [[{ ...UNKNOWN, name: 'scanner', cli: 'copilot' }], [['login', 'scanner', 'copilot']]],
    // A provider with a sign-in dialog wins over one that needs a terminal.
    [[{ ...UNKNOWN, name: 'g', cli: 'gemini' }, UNKNOWN], [['login', 'brainstorm', 'claude']]],
    [[{ ...UNKNOWN, name: 'g', cli: 'gemini' }], [['login', 'g', 'gemini'], ['terminal', 'g']]],
    // An agent already signed in does not hide the one that is not.
    [[{ ...UNKNOWN, name: 'ok', cli: 'copilot', state: 'running' }, UNKNOWN], [['login', 'brainstorm', 'claude']]],
    [[{ ...UNKNOWN, name: 'off', cli: 'copilot', enabled: false }, UNKNOWN], [['login', 'brainstorm', 'claude']]],
    [[{ ...UNKNOWN, cli: 'bob' }], [['settings', 'governor', null, 'Bob']]],
    [[{ ...UNKNOWN, cli: 'vllm' }], [['settings', 'governor', null, 'Model Gateways']]],
    [[], [['toast']]],
  ];
  for (const [agents, want] of cases) {
    const { ctx, calls } = welcomeContext(agents, true);
    ctx.welcomeShowLogin();
    assert.deepEqual(calls, want);
  }
});

test('the setup page never opens the agent panel, and hides one that is open', () => {
  const gated = welcomeContext([UNKNOWN], true);
  gated.ctx.welcomeShowAgentCard('brainstorm');
  assert.deepEqual(gated.calls, [['settings', 'agent', 'brainstorm', 'General']]);

  // The guide, outside the setup page, still focuses the agent.
  const open = welcomeContext([UNKNOWN], false);
  open.ctx.welcomeShowAgentCard('brainstorm');
  open.ctx.welcomeShowLogin();
  assert.deepEqual(open.calls, [['panel', 'brainstorm'], ['panel', 'brainstorm']]);

  const css = read('css/experience.css');
  const rule = css.slice(css.indexOf('body.onboarding-gate-open #oc-sidebar,'));
  const block = rule.slice(0, rule.indexOf('}'));
  assert.match(block, /body\.onboarding-gate-open #oc-agent-detail,/);
  assert.match(block, /display: none !important/);
});

test('the guide does not tick the login step for an unknown login', () => {
  const { ctx } = welcomeContext([UNKNOWN], false);
  const auto = vm.runInContext("WELCOME_STEPS.find(s => s.id === 'logins').auto", ctx);
  assert.equal(auto({ agents: [UNKNOWN] }), null);
  assert.equal(auto({ agents: [{ ...UNKNOWN, needsLogin: true }] }), false);
  assert.equal(auto({ agents: [{ ...UNKNOWN, state: 'running' }] }), true);
});

test('a finished sign-in asks for the setup steps at once', async () => {
  for (const gated of [true, false]) {
    const calls = [];
    const status = { textContent: '', style: {} };
    const ctx = vm.createContext({
      window: { hiveOnboardingGateActive: gated },
      document: { getElementById: id => (id === 'claude-callback-input' ? { value: 'the-code' } : status) },
      fetch: async url => { calls.push(url); return { json: async () => ({ status: 'complete', minStatusSeq: 7 }) }; },
      setTimeout: () => 0,
      showToast() {},
      noteStatusMutation: seq => calls.push(seq),
      hiveLoadOnboardingStatus: () => calls.push('setup steps'),
    });
    vm.runInContext(fn('gh-auth', 'providerSignInDone') + '\n' + fn('gh-auth', 'submitClaudeCode'), ctx);
    await ctx.submitClaudeCode();
    assert.deepEqual(calls, gated ? ['/api/claude-auth/exchange', 7, 'setup steps'] : ['/api/claude-auth/exchange', 7]);
  }
});

test('a finished Copilot sign-in asks for the setup steps too', async () => {
  const calls = [];
  const ctx = vm.createContext({
    window: { hiveOnboardingGateActive: true },
    document: { getElementById: () => null },
    fetch: async () => ({ json: async () => ({ logged_in: true, pending: false, minStatusSeq: 4, seat: {} }) }),
    noteStatusMutation: seq => calls.push(seq),
    hiveLoadOnboardingStatus: () => calls.push('setup steps'),
    showCopilotSeatVerdict: () => calls.push('verdict'),
  });
  vm.runInContext(fn('gh-auth', 'providerSignInDone') + '\n' + fn('gh-auth', 'pollCopilotAuth'), ctx);
  await ctx.pollCopilotAuth();
  assert.deepEqual(calls, [4, 'setup steps', 'verdict']);
});
