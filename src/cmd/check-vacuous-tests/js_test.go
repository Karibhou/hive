package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func jsNames(src string) string {
	return strings.Join(names(FindVacuousJS("x.test.js", []byte(src))), ",")
}

func TestFindVacuousJS(t *testing.T) {
	for _, tc := range []struct{ name, src, want string }{
		{"node:test", `const test = require('node:test');
const assert = require('node:assert/strict');
test('empty', () => {});
test('runs code', async () => { const r = load(); r.teardown(); });
test('asserts', () => { assert.equal(1, 1); });
test('bare assert', () => assert(ok));
test('options', { timeout: 5 }, () => { load(); });
test.only('only', () => {});
test.skip('skipped', () => {});
test.todo('later');
test('throws', () => { if (!ok) throw new Error('x'); });
test("double", function () { load(); });
`, "empty,runs code,options,only,double"},
		{"literals are not assertions", `test('comment', () => { /* assert(1) */ run(); // throw
});
test('string', () => { run('assert(1)', "throw"); });
test('template', () => { run(` + "`assert(1) ${a ? `throw` : '}'} throw`" + `); });
test('regex', () => { run(/assert(1)['"]/, a.replace(/[/'] throw/g, '')); });
test('template code', () => { run(` + "`${assert(1)}`" + `); });
test('division', () => { const x = (a + b) / 2; assert(x / 2); });
test('after if', () => { if (a) /'/.test(b); assert(b); });
`, "comment,string,template,regex"},
		{"context", `test('fail', (t) => { t.fail('x'); });
test('error', async t => { t.error('x'); });
test('skip', function (t) { t.skip('no git'); });
test('context assert', (t) => { t.assert.ok(1); });
test('only after', (t) => { t.after(() => {}); });
test('console', (t) => { console.error('x'); });
test('handed over', (t) => { checkAll(t); });
test('handed to setup', (t) => { setup(t); });
test('handed to check', (t) => { verify(t); });
test('subtest', async (t) => { await t.test('inner', () => { assert(1); }); });
function setup(t) { t.after(() => {}); }
function verify(t) { t.fail('x'); }
`, "only after,console,handed to setup"},
		{"helpers", `function direct() { assert.ok(1); }
const arrow = (a, b) => assert.equal(a, b);
const fnExpr = async function () { throw new Error('x'); };
function via() { return direct(); }
function plain() { return 1; }
// Loads the thing.
// setup-only: harness breakage
function load() { assert.ok(1); }
function loopA() { loopB(); }
function loopB() { loopA(); }
function assertNothing() { return 1; }
test('direct', () => { direct(); });
test('arrow', () => { arrow(1, 1); });
test('function expression', async () => { await fnExpr(); });
test('transitive', () => { via(); });
test('by name', () => { [1].forEach(direct); });
test('helper as callback', direct);
test('plain', () => { plain(); });
test('plain callback', plain);
test('setup-only', () => { load(); });
test('cycle', () => { loopA(); });
test('assert in name only', () => { assertNothing(); });
test('imported assert helper', () => { assertShape(x); });
test('object key', () => { run({ direct: 1 }); });
`, "plain,plain callback,setup-only,cycle,assert in name only,object key"},
		{"assert import names", `import { strict as check, equal } from 'node:assert';
const a = require('assert').strict;
const { deepEqual: same } = require('node:assert/strict');
test('renamed', () => { check(1); });
test('member', () => { equal(1, 1); });
test('default', () => { a.ok(1); });
test('destructured', () => { same(1, 1); });
test('none', () => { other(1); });
`, "none"},
		{"markers", `test('inside', () => {
  // vacuous: must not throw
  run();
});
// vacuous: smoke test
test('above', () => { run(); });
test('no reason', () => {
  // vacuous:
  run();
});
`, "no reason"},
		{"collector harness", `const tests = [];
function test(name, fn) { tests.push([name, fn]); }
test('empty', () => { run(); });
test('asserts', () => { assert(1); });
`, "empty"},
		{"catch-and-count harness", `let failures = 0;
async function check(name, fn) {
  try { await fn(); } catch (err) { failures++; throw err; }
}
await check('empty', async () => { run(); });
await check('asserts', async () => { assert(1); });
`, "empty"},
		{"not registrations", `if (/x/.test('a', () => {})) run();
const it = (n, id) => ({ n, id });
it(1, 'a');
re.test(x);
`, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := jsNames(tc.src); got != tc.want {
				t.Fatalf("findings = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestFindVacuousJSLineAndTitle(t *testing.T) {
	got := FindVacuousJS("x.test.js", []byte("#!/usr/bin/env node\n\ntest('#12: a \"b\"', () => {});\ntest('a' +\n  n, () => {});\n"))
	if len(got) != 2 || got[0].Line != 3 || got[0].Name != `#12: a "b"` || got[1].Name != "'a' + n" {
		t.Fatalf("findings = %+v", got)
	}
}

// TestFindVacuousJSUnterminated feeds the lexer sources that stop mid-token:
// it must return, whatever it finds, rather than index past the end.
func TestFindVacuousJSUnterminated(t *testing.T) {
	src := "#!x\nconst f = async function* g(a) { return `a${b}`; };\ntest('n', (t) => { f(t); /re[/]/g; x++ / 2; \"s\\\"\"; /* c */ }); // e"
	for i := range src {
		for _, f := range FindVacuousJS("x.test.js", []byte(src[:i])) {
			if f.Line != 3 {
				t.Fatalf("prefix %d: finding on line %d, want 3", i, f.Line)
			}
		}
	}
}

// TestJSBaselineRoundTrip drives the gate over a tree with one vacuous node
// test: red without a baseline entry, green with the one -write seeds, and the
// quoted name survives spaces, quotes and a '#'.
func TestJSBaselineRoundTrip(t *testing.T) {
	js, goRoot := t.TempDir(), t.TempDir()
	const body = "test('#12: says \"hi\"', () => {});\ntest('#12: says \"hi\"', () => {});\ntest('ok', () => { assert(1); });\n"
	for rel, src := range map[string]string{
		"bin/a.test.js":              body,
		"bin/a.js":                   body,
		"bin/node_modules/b.test.js": body,
		"bin/testdata/c.test.js":     body,
	} {
		p := filepath.Join(js, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	base := filepath.Join(t.TempDir(), "base.txt")
	if err := os.WriteFile(base, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if code := run([]string{"-baseline", base, "-js", js, goRoot}); code != 1 {
		t.Fatalf("exit = %d, want 1 for a new assert-nothing node test", code)
	}
	if code := run([]string{"-baseline", base, goRoot}); code != 0 {
		t.Fatalf("exit = %d, want 0 without -js", code)
	}
	if code := run([]string{"-baseline", base, "-write", "-js", js, goRoot}); code != 0 {
		t.Fatalf("exit = %d, want 0 for -write", code)
	}
	b, err := os.ReadFile(base)
	if err != nil {
		t.Fatal(err)
	}
	if want := `bin/a.test.js "#12: says \"hi\""` + "\n"; !strings.HasSuffix(string(b), "instead.\n"+want) {
		t.Fatalf("seeded baseline = %q, want the one entry %q", b, want)
	}
	if code := run([]string{"-baseline", base, "-js", js, goRoot}); code != 0 {
		t.Fatalf("exit = %d, want 0 when the seeded baseline gates its own tree", code)
	}
	if code := run([]string{"-baseline", base, "-js", filepath.Join(js, "missing"), goRoot}); code != 2 {
		t.Fatalf("exit = %d, want 2 for a missing -js root", code)
	}
}

func TestReadBaselineJSEntries(t *testing.T) {
	set, err := ReadBaseline(strings.NewReader("a.test.js \"x # y\" # why\n"))
	if err != nil {
		t.Fatal(err)
	}
	if !set[`a.test.js "x # y"`] {
		t.Fatalf("set = %v", set)
	}
	for _, bad := range []string{"a.test.js bare name\n", "a.test.js \"x\" trailing\n", "a.test.js\n"} {
		if _, err := ReadBaseline(strings.NewReader(bad)); err == nil {
			t.Errorf("want an error for %q", bad)
		}
	}
}
