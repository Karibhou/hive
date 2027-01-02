package main

import (
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// The JavaScript half of the gate (hivecommons/hive#29632). The node suites
// have no go/ast equivalent in the standard library, so this is a lexical
// reading: comments, string and template text and regex literals are blanked,
// and what is left is matched by brackets and identifiers.
//
// A registration is a call of `test` or `it` (node:test's, or a suite's own
// collector) or of any same-file harness declared as `function x(name, fn)`.
// Its callback asserts when it, or a same-file function it names, transitively,
//
//   - uses `assert`, a name imported from the assert module, or calls assert*;
//   - calls fail/error/fatal/skip/todo/plan/assert on its test context, or
//     hands that context to a function the gate cannot read; or
//   - contains a `throw`.
//
// A same-file function whose leading comment carries `setup-only: <reason>`
// never counts, and `// vacuous: <reason>` marks a deliberate smoke test, both
// as in Go suites.

const jsTestSuffix = ".test.js"

var (
	jsVacuousMarker   = regexp.MustCompile(`(?://|\*)[ \t]*vacuous:[ \t]*\S`)
	jsSetupOnlyMarker = regexp.MustCompile(`(?m)^[ \t/*]*setup-only:[ \t]*\S`)
	jsAssertImport    = regexp.MustCompile(`(?:const|let|var|import)\s+(?:\{([^}]*)\}|([\w$]+))\s*(?:=\s*require\(\s*|from\s*)['"](?:node:)?assert(?:/strict)?['"]`)
	jsFirstParam      = regexp.MustCompile(`^\s*(?:async\b\s*)?(?:function\b\s*[\w$]*\s*)?\(?\s*([A-Za-z_$][\w$]*)\s*(?:[,)]|=>)`)
	// jsRegexKeyword lists the words after which a `/` starts a regex literal.
	jsRegexKeyword = wordSet("return typeof case in of delete void throw new do else instanceof yield await")
	jsParenKeyword = wordSet("if while for with")
	jsContextFails = wordSet("fail error fatal skip todo plan assert")
)

func wordSet(s string) map[string]bool {
	set := map[string]bool{}
	for _, w := range strings.Fields(s) {
		set[w] = true
	}
	return set
}

// ScanJS returns the vacuous tests of every *.test.js under root.
func ScanJS(root string) ([]Finding, error) {
	var out []Finding
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			switch d.Name() {
			case ".git", "vendor", "node_modules", "testdata":
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(p, jsTestSuffix) {
			return nil
		}
		src, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, p)
		out = append(out, FindVacuousJS(filepath.ToSlash(rel), src)...)
		return nil
	})
	return out, err
}

// span is a half-open byte range of a source file.
type span struct{ start, end int }

// jsFunc is one named same-file function.
type jsFunc struct {
	params    span
	body      span
	setupOnly bool
}

type jsFile struct {
	src      []byte
	code     []byte // src with comments and literal text blanked
	comments []byte // src with everything but comments blanked
	idents   []span
	funcs    map[string][]*jsFunc
	asserts  map[string]bool // names bound to the assert module or its members
}

// FindVacuousJS returns the unmarked assert-nothing registrations of one file.
func FindVacuousJS(name string, src []byte) []Finding {
	f := parseJS(src)
	harness := map[string]bool{"test": true, "it": true}
	for n, fns := range f.funcs {
		for _, fn := range fns {
			if f.isHarness(fn) {
				harness[n] = true
			}
		}
	}
	// A harness is where a test is registered, never an assertion helper.
	for n := range harness {
		delete(f.funcs, n)
	}
	var out []Finding
	for i, id := range f.idents {
		if !harness[f.text(id)] || f.prev(id.start) == '.' || (i > 0 && f.text(f.idents[i-1]) == "function") {
			continue
		}
		open := f.skipSpace(id.end)
		if open < len(f.code) && f.code[open] == '.' {
			// test.only runs; test.skip and test.todo report themselves, and
			// any other member (test.before) registers no test.
			if i+1 >= len(f.idents) || f.text(f.idents[i+1]) != "only" {
				continue
			}
			open = f.skipSpace(f.idents[i+1].end)
		}
		if open >= len(f.code) || f.code[open] != '(' {
			continue
		}
		args := f.args(open)
		if len(args) == 0 {
			continue
		}
		title, rest := args[0], args[0]
		if len(args) > 1 {
			rest = span{args[1].start, args[len(args)-1].end}
		}
		callback := args[len(args)-1]
		if !f.hasFunction(rest) && len(f.funcs[strings.TrimSpace(string(f.code[callback.start:callback.end]))]) == 0 {
			continue // a callback the gate cannot read is assumed to assert
		}
		end := f.match(open)
		if jsVacuousMarker.Match(f.comments[f.leadingComment(id.start):end]) {
			continue
		}
		handle := ""
		if m := jsFirstParam.FindSubmatch(f.code[callback.start:callback.end]); m != nil {
			handle = string(m[1])
		}
		if f.canFail(rest, handle) {
			continue
		}
		out = append(out, Finding{Path: name, Name: f.title(title), Line: 1 + bytes.Count(src[:id.start], []byte("\n"))})
	}
	return out
}

// title is the registration's name: a plain literal without its quotes,
// anything else as written, on one line.
func (f *jsFile) title(s span) string {
	t := strings.Join(strings.Fields(string(f.src[s.start:s.end])), " ")
	if n := len(t); n >= 2 && strings.IndexByte("'\"`", t[0]) >= 0 && strings.IndexByte(t[1:], t[0]) == n-2 {
		return t[1 : n-1]
	}
	return t
}

// isHarness recognizes a suite's own `function check(name, fn)`: two plain
// parameters, the first called name and the second called fn.
func (f *jsFile) isHarness(fn *jsFunc) bool {
	p := strings.Split(string(f.code[fn.params.start:fn.params.end]), ",")
	return len(p) == 2 && strings.TrimSpace(p[0]) == "name" && strings.TrimSpace(p[1]) == "fn"
}

// canFail reports whether the code in s, or any same-file function reachable
// from it by name, carries a failure signal.
func (f *jsFile) canFail(s span, handle string) bool {
	seen := map[*jsFunc]bool{}
	type item struct {
		s      span
		handle string
	}
	queue := []item{{s, handle}}
	for len(queue) > 0 {
		it := queue[0]
		queue = queue[1:]
		for i := f.firstIdent(it.s.start); i < len(f.idents) && f.idents[i].end <= it.s.end; i++ {
			id := f.idents[i]
			word, prev, next := f.text(id), f.prev(id.start), f.next(id.end)
			member := prev == '.' && !f.isSpread(id.start)
			if member {
				owner := i > 0 && it.handle != "" && f.text(f.idents[i-1]) == it.handle
				if (owner && jsContextFails[word]) || (next == '(' && strings.HasPrefix(word, "assert")) {
					return true
				}
				continue
			}
			if next == ':' && (prev == '{' || prev == ',') {
				continue // an object key
			}
			if fns := f.funcs[word]; len(fns) > 0 {
				for _, fn := range fns {
					if !fn.setupOnly && !seen[fn] {
						seen[fn] = true
						h := ""
						if m := jsFirstParam.FindSubmatch(append(append([]byte("("), f.code[fn.params.start:fn.params.end]...), ')')); m != nil && string(m[1]) == "t" {
							h = "t"
						}
						queue = append(queue, item{fn.body, h})
					}
				}
				continue
			}
			if word == "throw" || f.asserts[word] || (next == '(' && strings.HasPrefix(word, "assert")) {
				return true
			}
			if word == it.handle && word != "" && (prev == '(' || prev == ',') && (next == ')' || next == ',') && f.passedToUnknown(id.start, it.s.start) {
				return true
			}
		}
	}
	return false
}

// passedToUnknown reports whether the identifier at pos is an argument of a
// call whose callee is not a same-file function.
func (f *jsFile) passedToUnknown(pos, floor int) bool {
	depth := 0
	for i := pos - 1; i >= floor; i-- {
		switch f.code[i] {
		case ')', ']', '}':
			depth++
		case '[', '{':
			if depth == 0 {
				return false
			}
			depth--
		case '(':
			if depth > 0 {
				depth--
				continue
			}
			end := i
			for end > floor && isJSSpace(f.code[end-1]) {
				end--
			}
			start := end
			for start > floor && isJSIdent(f.code[start-1]) {
				start--
			}
			callee := string(f.code[start:end])
			// No callee, or the word before a parameter list: not a call.
			if callee == "" || callee == "async" || callee == "function" {
				return false
			}
			return len(f.funcs[callee]) == 0
		}
	}
	return false
}

func parseJS(src []byte) *jsFile {
	f := &jsFile{src: src, funcs: map[string][]*jsFunc{}, asserts: map[string]bool{"assert": true}}
	f.code, f.comments = maskJS(src)
	for i := 0; i < len(f.code); {
		if !isJSIdent(f.code[i]) {
			i++
			continue
		}
		j := i
		for j < len(f.code) && isJSIdent(f.code[j]) {
			j++
		}
		if f.code[i] < '0' || f.code[i] > '9' {
			f.idents = append(f.idents, span{i, j})
		}
		i = j
	}
	for _, m := range jsAssertImport.FindAllSubmatch(src, -1) {
		if len(m[2]) > 0 {
			f.asserts[string(m[2])] = true
		}
		for _, item := range strings.Split(string(m[1]), ",") {
			if w := strings.FieldsFunc(item, func(r rune) bool { return r == ':' || r == ' ' || r == '\n' || r == '\t' }); len(w) > 0 {
				f.asserts[w[len(w)-1]] = true
			}
		}
	}
	for i, id := range f.idents {
		f.collectFunc(i, id)
	}
	return f
}

// collectFunc records the function named by identifier i: a declaration
// (`function x() {}`) or a binding (`x = () => …`, `x = function () {}`).
func (f *jsFile) collectFunc(i int, id span) {
	p := f.skipSpace(id.end)
	if p >= len(f.code) || f.prev(id.start) == '.' {
		return
	}
	declared := i > 0 && f.text(f.idents[i-1]) == "function"
	if !declared {
		if f.code[p] != '=' || p+1 >= len(f.code) || f.code[p+1] == '=' || f.code[p+1] == '>' {
			return
		}
		p = f.skipSpace(p + 1)
		p = f.skipWord(p, "async")
		if q := f.skipWord(p, "function"); q != p {
			declared, p = true, q
			if p < len(f.code) && f.code[p] == '*' {
				p = f.skipSpace(p + 1)
			}
			for p < len(f.code) && isJSIdent(f.code[p]) {
				p++
			}
			p = f.skipSpace(p)
		}
	}
	if p >= len(f.code) {
		return
	}
	fn := &jsFunc{}
	if f.code[p] == '(' {
		end := f.match(p)
		fn.params = span{p + 1, end - 1}
		p = f.skipSpace(end)
	} else {
		start := p
		for p < len(f.code) && isJSIdent(f.code[p]) {
			p++
		}
		fn.params = span{start, p}
		p = f.skipSpace(p)
	}
	if !declared {
		if !bytes.HasPrefix(f.code[p:], []byte("=>")) {
			return
		}
		p = f.skipSpace(p + 2)
	}
	if p >= len(f.code) {
		return
	}
	if f.code[p] == '{' {
		fn.body = span{p, f.match(p)}
	} else if !declared {
		fn.body = span{p, f.exprEnd(p)}
	} else {
		return
	}
	fn.setupOnly = jsSetupOnlyMarker.Match(f.comments[f.leadingComment(id.start):id.start])
	f.funcs[f.text(id)] = append(f.funcs[f.text(id)], fn)
}

// leadingComment returns where the comment block directly above pos's line
// starts, or the start of that line when there is none.
func (f *jsFile) leadingComment(pos int) int {
	start := bytes.LastIndexByte(f.code[:pos], '\n') + 1
	for start > 0 {
		above := bytes.LastIndexByte(f.code[:start-1], '\n') + 1
		if len(bytes.TrimSpace(f.code[above:start])) > 0 || len(bytes.TrimSpace(f.comments[above:start])) == 0 {
			break
		}
		start = above
	}
	return start
}

// args splits the call whose parenthesis opens at open on its top-level commas.
func (f *jsFile) args(open int) []span {
	end := f.match(open) - 1
	var out []span
	start := open + 1
	add := func(to int) {
		if len(bytes.TrimSpace(f.code[start:to])) > 0 {
			out = append(out, span{f.skipSpace(start), to})
		}
	}
	for i := start; i < end; i++ {
		switch f.code[i] {
		case '(', '[', '{':
			i = f.match(i) - 1
		case ',':
			add(i)
			start = i + 1
		}
	}
	if start < end {
		add(end)
	}
	return out
}

// match returns the offset just past the bracket closing the one at open.
func (f *jsFile) match(open int) int {
	depth := 0
	for i := open; i < len(f.code); i++ {
		switch f.code[i] {
		case '(', '[', '{':
			depth++
		case ')', ']', '}':
			if depth--; depth == 0 {
				return i + 1
			}
		}
	}
	return len(f.code)
}

// exprEnd returns where the expression starting at p stops.
func (f *jsFile) exprEnd(p int) int {
	for ; p < len(f.code); p++ {
		switch f.code[p] {
		case '(', '[', '{':
			p = f.match(p) - 1
		case ')', ']', '}', ',', ';':
			return p
		}
	}
	return len(f.code)
}

func (f *jsFile) hasFunction(s span) bool {
	if bytes.Contains(f.code[s.start:s.end], []byte("=>")) {
		return true
	}
	for i := f.firstIdent(s.start); i < len(f.idents) && f.idents[i].end <= s.end; i++ {
		if f.text(f.idents[i]) == "function" {
			return true
		}
	}
	return false
}

// firstIdent returns the index of the first identifier starting at or after pos.
func (f *jsFile) firstIdent(pos int) int {
	lo, hi := 0, len(f.idents)
	for lo < hi {
		if mid := (lo + hi) / 2; f.idents[mid].start < pos {
			lo = mid + 1
		} else {
			hi = mid
		}
	}
	return lo
}

func (f *jsFile) text(s span) string { return string(f.code[s.start:s.end]) }

func (f *jsFile) skipSpace(p int) int {
	for p < len(f.code) && isJSSpace(f.code[p]) {
		p++
	}
	return p
}

// skipWord steps over the keyword w at p and the space after it, if present.
func (f *jsFile) skipWord(p int, w string) int {
	end := p + len(w)
	if end < len(f.code) && string(f.code[p:end]) == w && !isJSIdent(f.code[end]) {
		return f.skipSpace(end)
	}
	return p
}

// prev and next return the nearest non-space byte around an offset, 0 at an end.
func (f *jsFile) prev(p int) byte {
	for p--; p >= 0; p-- {
		if !isJSSpace(f.code[p]) {
			return f.code[p]
		}
	}
	return 0
}

func (f *jsFile) next(p int) byte {
	if p = f.skipSpace(p); p < len(f.code) {
		return f.code[p]
	}
	return 0
}

func (f *jsFile) isSpread(p int) bool {
	return bytes.HasSuffix(bytes.TrimRight(f.code[:p], " \t\r\n"), []byte("..."))
}

func isJSSpace(c byte) bool { return c == ' ' || c == '\t' || c == '\n' || c == '\r' }

func isJSIdent(c byte) bool {
	return c == '_' || c == '$' || c >= 0x80 || (c >= '0' && c <= '9') || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

// maskJS returns src twice, byte for byte as long: once with comments, string
// and template text and regex literals blanked (string delimiters and the code
// inside `${…}` stay), once with only the comments kept. Newlines stay in both.
func maskJS(src []byte) (code, comments []byte) {
	code, comments = make([]byte, len(src)), make([]byte, len(src))
	for i, c := range src {
		code[i], comments[i] = ' ', ' '
		if c == '\n' {
			code[i], comments[i] = '\n', '\n'
		}
	}
	var (
		templates []int  // brace depth at which each open `${` closes
		depth     int    // open braces
		parens    []bool // for each open paren: does `if (…)` and the like own it
		value     bool   // the last token ended a value, so `/` divides
		word      string // the last token, when it was a word
	)
	comment := func(from, to int) { copy(comments[from:to], src[from:to]) }
	// template blanks template text from i on and returns where code resumes.
	template := func(i int) int {
		for i < len(src) {
			switch {
			case src[i] == '\\':
				i += 2
			case src[i] == '`':
				code[i] = '`'
				value, word = true, ""
				return i + 1
			case src[i] == '$' && i+1 < len(src) && src[i+1] == '{':
				templates = append(templates, depth)
				value, word = false, ""
				return i + 2
			default:
				i++
			}
		}
		return len(src)
	}
	i := 0
	if bytes.HasPrefix(src, []byte("#!")) {
		i = lineEnd(src, 0)
		comment(0, i)
	}
	for i < len(src) {
		c := src[i]
		switch {
		case isJSSpace(c):
			i++
		case c == '/' && i+1 < len(src) && src[i+1] == '/':
			end := lineEnd(src, i)
			comment(i, end)
			i = end
		case c == '/' && i+1 < len(src) && src[i+1] == '*':
			end := len(src)
			if n := bytes.Index(src[i+2:], []byte("*/")); n >= 0 {
				end = i + 2 + n + 2
			}
			comment(i, end)
			i = end
		case c == '\'' || c == '"':
			code[i] = c
			for i++; i < len(src) && src[i] != c && src[i] != '\n'; i++ {
				if src[i] == '\\' {
					i++
				}
			}
			if i < len(src) && src[i] == c {
				code[i] = c
				i++
			}
			value, word = true, ""
		case c == '`':
			code[i] = '`'
			i = template(i + 1)
		case c == '/' && !value:
			if end := regexEnd(src, i); end > 0 {
				i, value, word = end, true, ""
				continue
			}
			code[i] = c
			i++
		case isJSIdent(c):
			j := i
			for j < len(src) && isJSIdent(src[j]) {
				j++
			}
			copy(code[i:j], src[i:j])
			word = string(src[i:j])
			value = !jsRegexKeyword[word]
			i = j
		default:
			code[i] = c
			next := false
			switch c {
			case '(':
				parens = append(parens, jsParenKeyword[word])
			case ')':
				next = true
				if n := len(parens); n > 0 {
					next = !parens[n-1]
					parens = parens[:n-1]
				}
			case ']':
				next = true
			case '{':
				depth++
			case '}':
				if n := len(templates); n > 0 && templates[n-1] == depth {
					templates = templates[:n-1]
					code[i] = ' '
					i = template(i + 1)
					continue
				}
				depth--
			case '+', '-':
				// `x++ / 2` divides; `a + /re/` does not.
				next = value && i+1 < len(src) && src[i+1] == c
				if next {
					i++
					code[i] = c
				}
			}
			value, word = next, ""
			i++
		}
	}
	return code, comments
}

func lineEnd(src []byte, i int) int {
	if n := bytes.IndexByte(src[i:], '\n'); n >= 0 {
		return i + n
	}
	return len(src)
}

// regexEnd returns the offset past the regex literal opening at i, flags
// included, or 0 when the line ends first and the slash was no regex.
func regexEnd(src []byte, i int) int {
	class := false
	for i++; i < len(src) && src[i] != '\n'; i++ {
		switch src[i] {
		case '\\':
			i++
		case '[':
			class = true
		case ']':
			class = false
		case '/':
			if class {
				continue
			}
			for i++; i < len(src) && isJSIdent(src[i]); i++ {
			}
			return i
		}
	}
	return 0
}
