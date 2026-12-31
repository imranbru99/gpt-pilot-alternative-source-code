package trace

import (
	"strings"
	"testing"
	"time"
)

func TestRead(t *testing.T) {
	for name, c := range map[string]struct {
		in, lang, kind, prob, msg, file string
		line                            int
		hint                            string
	}{
		"go panic": {"panic: runtime error: invalid memory address or nil pointer dereference\n[signal SIGSEGV]\n\ngoroutine 1 [running]:\nexample.org/tide/internal/table.(*Table).Next(0x0, {0x1, 0x2})\n\t/home/x/tide/internal/table/table.go:41 +0x1d\nmain.main()\n\t/home/x/tide/main.go:17 +0x25\nexit status 2", "Go", "panic", "", "runtime error: invalid memory address or nil pointer dereference", "/home/x/tide/internal/table/table.go", 41, "before it has a value"},
		"go test":  {"=== RUN   TestNext\n--- FAIL: TestNext (0.00s)\n    table_test.go:23: got 14:10, want 14:40\nFAIL\nFAIL\texample.org/tide\t0.003s", "Go", "failed test", "TestNext", "got 14:10, want 14:40", "table_test.go", 23, "another one than the test expects"},
		"go build": {"# example.org/tide\n./main.go:12:2: undefined: Foo", "Go", "does not compile", "", "undefined: Foo", "./main.go", 12, "not known"},
		"python":   {"Traceback (most recent call last):\n  File \"/srv/app/main.py\", line 9, in <module>\n    run()\n  File \"/srv/app/tide.py\", line 4, in run\n    return d['x']\n           ~^^^^^\nKeyError: 'x'", "Python", "exception", "KeyError", "'x'", "/srv/app/tide.py", 4, "key"},
		"syntax":   {"  File \"a.py\", line 3\n    def x(:\n          ^\nSyntaxError: invalid syntax", "Python", "exception", "SyntaxError", "invalid syntax", "a.py", 3, "as code"},
		"pytest":   {"    def test_next():\n>       assert next(3) == 4\nE       assert 3 == 4\n\ntest_tide.py:7: AssertionError\n=== short test summary info ===\nFAILED test_tide.py::test_next - assert 3 == 4", "Python", "failed test", "", "assert 3 == 4", "test_tide.py", 7, "another one"},
		"node":     {"/srv/app/index.js:5\n  return x.y.z\n             ^\n\nTypeError: Cannot read properties of undefined (reading 'z')\n    at next (/srv/app/index.js:5:14)\n    at Module._compile (node:internal/modules/cjs/loader:1376:14)", "JavaScript", "exception", "TypeError", "Cannot read properties of undefined (reading 'z')", "/srv/app/index.js", 5, "before it has a value"},
		"ts":       {"src/a.ts(3,7): error TS2322: Type 'string' is not assignable to type 'number'.", "TypeScript", "does not compile", "TS2322", "Type 'string' is not assignable to type 'number'.", "src/a.ts", 3, "another type"},
		"java":     {"Exception in thread \"main\" java.lang.IllegalStateException: no table\n\tat org.tide.Table.next(Table.java:31)\n\tat java.base/java.lang.Thread.run(Thread.java:840)\nCaused by: java.lang.NullPointerException\n\tat org.tide.Load.read(Load.java:12)", "Java", "exception", "java.lang.IllegalStateException", "no table", "org/tide/Table.java", 31, "before it has a value"},
		"javac":    {"src/A.java:4: error: cannot find symbol", "Java", "does not compile", "", "cannot find symbol", "src/A.java", 4, "not known"},
		"rust":     {"error[E0425]: cannot find value `x`\n --> src/main.rs:4:5\n  |", "", "problem", "", "", "src/main.rs", 4, ""},
		"plain":    {"starting\nld: library not found for -lz\n", "", "problem", "", "ld: library not found for -lz", "", 0, ""},
	} {
		r := Read(c.in)
		if r.Lang != c.lang || len(r.Problems) == 0 {
			t.Errorf("%s: %+v", name, r)
			continue
		}
		p := r.Problems[0]
		if p.Kind != c.kind || p.Name != c.prob || p.Message != c.msg {
			t.Errorf("%s: %+v", name, p)
		}
		if c.file != "" && (len(p.Places) == 0 || p.Places[0].File != c.file || p.Places[0].Line != c.line || !p.Places[0].Ours) {
			t.Errorf("%s: %+v", name, p.Places)
		}
		if c.hint != "" && (len(r.Hints) == 0 || !strings.Contains(r.Hints[0].Cause+r.Hints[0].Try, c.hint)) {
			t.Errorf("%s: %+v", name, r.Hints)
		}
		for _, q := range p.Places {
			if strings.Contains(q.File, "node:") && q.Ours || strings.Contains(q.File, "Thread.java") && q.Ours {
				t.Errorf("%s: a file of the language counts as ours: %+v", name, q)
			}
		}
	}
	for _, s := range []string{"", "ok  \texample.org/tide\t0.01s", "PASS\nok"} {
		if r := Read(s); len(r.Problems)+len(r.Hints) > 0 {
			t.Errorf("%q: %+v", s, r)
		}
	}
}

func TestResolve(t *testing.T) {
	names := []string{"main.go", "internal/table/table.go", "a/x.go", "b/x.go", "src/org/tide/Table.java"}
	for f, want := range map[string]string{"/home/x/tide/main.go": "main.go", "table.go": "internal/table/table.go", "./main.go": "main.go", `C:\w\internal\table\table.go`: "internal/table/table.go", "x.go": "", "org/tide/Table.java": "src/org/tide/Table.java", "/usr/lib/go/fmt.go": "", "": "", "../../etc/passwd": ""} {
		if got := Resolve(f, names); got != want {
			t.Errorf("%s gave %q", f, got)
		}
	}
}

func FuzzRead(f *testing.F) {
	f.Add("panic: x\ngoroutine 1\n\ta.go:1 +0x1\n--- FAIL: T")
	f.Add("Traceback (most recent call last):\n  File \"a\", line 1")
	f.Fuzz(func(t *testing.T, s string) { Read(s) })
}

func TestSlowInput(t *testing.T) {
	at := time.Now()
	for _, s := range []string{strings.Repeat("a", 300000), strings.Repeat("a:1:", 60000), strings.Repeat("  at x (", 40000), strings.Repeat("panic: x\n", 40000), strings.Repeat("expected ", 30000), strings.Repeat("File \"a\", line 1\n", 30000)} {
		Read(s)
	}
	if d := time.Since(at); d > 30*time.Second {
		t.Error(d)
	}
}
