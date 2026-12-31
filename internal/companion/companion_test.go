package companion

import (
	"os"
	"strings"
	"testing"

	"github.com/imranbru99/gpt-pilot-alternative-source-code/internal/source"
)

func TestReadChecks(t *testing.T) {
	cs, err := ReadChecks("# x\n\ntest: go test ./... -run 'A B' \"c d\" e\\ f\nvet:go vet\n")
	if err != nil || len(cs) != 2 || strings.Join(cs[0].Args, "|") != "go|test|./...|-run|A B|c d|e f" {
		t.Fatal(cs, err)
	}
	for _, s := range []string{"test go", "Test: go", "a: go\na: go", "a: ", "a: 'open", "a: go && rm", "a: go; rm", "a: echo $HOME", "a: `x`", "a: x > y", "a b: go", "../a: go", "a: ''", "a: go \\"} {
		if cs, err := ReadChecks(s); err == nil {
			t.Errorf("%q was taken: %v", s, cs)
		}
	}
}

func FuzzSplit(f *testing.F) {
	f.Add("go test 'a b' \"c\"")
	f.Fuzz(func(t *testing.T, s string) {
		if a, err := split(s); err == nil && (len(a) == 0 || a[0] == "") {
			t.Fatalf("%q gives %q", s, a)
		}
	})
}

func TestCheckServer(t *testing.T) {
	for s, ok := range map[string]bool{"https://a.example": true, "https://a.example/cairn/": true, "http://localhost:8080": true, "http://127.0.0.1:9": true, "http://[::1]:9": true, "http://a.example": false, "ftp://a": false, "a.example": false, "https://u:p@a.example": false, "": false, "http://127.0.0.1.evil.example": false, "http://localhost.evil.example": false} {
		if _, err := CheckServer(s, false); (err == nil) != ok {
			t.Errorf("%q: %v", s, err)
		}
	}
	if _, err := CheckServer("http://a.example", true); err != nil {
		t.Error(err)
	}
}

func TestEnds(t *testing.T) {
	e := &ends{}
	for i := range 100000 {
		_, _ = e.Write([]byte(strings.Repeat("x", i%50) + "\n"))
	}
	_, _ = e.Write([]byte("the end\n"))
	s := e.String()
	if len(s) > mostHead+mostTail+100 || !strings.Contains(s, "bytes left out") || !strings.HasSuffix(s, "\nthe end\n") {
		t.Fatal(len(s))
	}
	if len(e.tail) > 3*mostTail {
		t.Fatal("it keeps too much:", len(e.tail))
	}
	short := &ends{}
	_, _ = short.Write([]byte("a\nb"))
	if short.String() != "a\nb" {
		t.Fatal(short.String())
	}
}

func TestOwnFolderIsPrivate(t *testing.T) {
	d := t.TempDir()
	f, err := Open(d)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := f.save("link", Link{"http://localhost", "k"}); err != nil {
		t.Fatal(err)
	}
	i, err := os.Stat(d + "/.cairn/link")
	if err != nil || i.Mode().Perm() != 0o600 {
		t.Fatal(i.Mode(), err)
	}
	if b, _ := os.ReadFile(d + "/.cairn/.gitignore"); string(b) != "*\n" {
		t.Fatal("git would take the key")
	}
	tr, _, err := f.Scan(nil, []string{"**"}, source.Tree{})
	if err != nil || len(tr) != 0 {
		t.Fatal("the key would be sent", tr, err)
	}
	e := t.TempDir()
	if err := os.Symlink(d, e+"/.cairn"); err != nil {
		t.Skip(err)
	}
	if _, err := Open(e); err == nil {
		t.Fatal("a link was taken for the own folder")
	}
}
