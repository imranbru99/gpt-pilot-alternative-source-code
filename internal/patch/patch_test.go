package patch

import (
	"errors"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func patched(t testing.TB, a string, hs []Hunk) string {
	t.Helper()
	moved := 0
	for _, h := range hs {
		out, _, shifted, err := Put(a, h, moved)
		if err != nil || shifted {
			t.Fatalf("hunk %+v into %q: %v, shifted %v", h, a, err, shifted)
		}
		add, del := h.Count()
		a, moved = out, moved+add-del
	}
	return a
}

func trip(t testing.TB, a, b string) {
	t.Helper()
	hs := Diff(a, b)
	if got := patched(t, a, hs); got != b {
		t.Fatalf("%q -> %q gave %q", a, b, got)
	}
	if a == b {
		return
	}
	fs := []File{{Old: "x y/ä.go", New: "x y/ä.go", Hunks: hs}}
	back, err := Parse(Format(fs))
	if err != nil || !reflect.DeepEqual(back, fs) {
		t.Fatalf("written and read again: %v\n%s\n%+v\n%+v", err, Format(fs), fs, back)
	}
}

func text(r *rand.Rand, n int) string {
	var b strings.Builder
	words := []string{"a", "b", "c", "", "}", "return", "-- x", "++ y", "\\ z", "@@ -1 +1 @@", " ", "ünï", "\r", "diff --git a/x b/x"}
	end := []string{"\n", "\r\n"}[r.IntN(2)]
	for range r.IntN(n + 1) {
		b.WriteString(words[r.IntN(len(words))] + end)
	}
	if r.IntN(3) == 0 {
		return strings.TrimSuffix(b.String(), end)
	}
	return b.String()
}

func edited(r *rand.Rand, a string) string {
	ls := Split(a)
	for range r.IntN(5) {
		if len(ls) == 0 {
			break
		}
		i := r.IntN(len(ls))
		switch r.IntN(3) {
		case 0:
			ls = append(ls[:i:i], ls[i+1:]...)
		case 1:
			ls = append(ls[:i:i], append([]string{"new " + ls[r.IntN(len(ls))]}, ls[i:]...)...)
		case 2:
			ls[i] = "x" + ls[i]
		}
	}
	return strings.Join(ls, "")
}

func TestRoundTrips(t *testing.T) {
	for _, c := range [][2]string{{"", ""}, {"", "a"}, {"", "a\n"}, {"a", ""}, {"a\n", ""}, {"a", "a\n"}, {"a\n", "a"}, {"\n", ""}, {"a\r\nb\r\n", "a\nb\n"}, {"a\nb", "a\nb\nc"}, {"\r", "\r\n"}, {"1\n2\n3\n4\n5\n6\n7\n8\n9\n", "1\n2\nx\n4\n5\n6\n7\n8\ny\n"}} {
		trip(t, c[0], c[1])
	}
	for seed := range uint64(6000) {
		r := rand.New(rand.NewPCG(seed, 1))
		a := text(r, 40)
		b := edited(r, a)
		if seed%3 == 0 {
			b = text(r, 40)
		}
		trip(t, a, b)
	}
}

// Accepting any choice of hunks in any order must never damage a line that no hunk touches.
func TestAnyChoiceInAnyOrder(t *testing.T) {
	for seed := range uint64(1500) {
		r := rand.New(rand.NewPCG(seed, 2))
		ls := []string{}
		for i := range 60 {
			ls = append(ls, strings.Repeat("l", 1+i)+"\n")
		}
		now := append([]string{}, ls...)
		for i := 3; i < 60; i += 10 {
			now[i] = "changed " + ls[i] + strings.Repeat("more "+ls[i], r.IntN(3))
		}
		a := strings.Join(ls, "")
		hs := Diff(a, strings.Join(now, ""))
		if len(hs) != 6 {
			t.Fatal(len(hs))
		}
		want := append([]string{}, ls...)
		for _, k := range r.Perm(6)[:r.IntN(7)] {
			out, _, _, err := Put(a, hs[k], 0)
			if err != nil {
				t.Fatal(err)
			}
			a, want[3+10*k] = out, now[3+10*k]
			if _, _, _, err := Put(a, hs[k], 0); !errors.Is(err, ErrDone) {
				t.Fatalf("the same hunk twice: %v", err)
			}
		}
		if a != strings.Join(want, "") {
			t.Fatalf("seed %d:\n%s", seed, a)
		}
	}
}

func TestConflicts(t *testing.T) {
	a := "one\ntwo\nthree\nfour\nfive\n"
	h := Diff(a, "one\ntwo\nTHREE\nfour\nfive\n")[0]
	if out, at, shifted, err := Put("zero\n"+a, h, 0); err != nil || !shifted || at != 2 || out != "zero\none\ntwo\nTHREE\nfour\nfive\n" {
		t.Fatal(out, at, shifted, err)
	}
	for text, want := range map[string]error{"one\ntwo\n3\nfour\nfive\n": ErrMiss, "x\n" + a + a: ErrMany, "": ErrMiss, "one\ntwo\nTHREE\nfour\nfive\n": ErrDone, "one\r\ntwo\r\nthree\r\nfour\r\nfive\r\n": ErrMiss} {
		if out, _, _, err := Put(text, h, 0); err != want || out != text {
			t.Errorf("%q: %v", text, err)
		}
	}
	// a patch that takes the last line ending away, after somebody wrote more
	h = Diff("a\nb\n", "a\nb")[0]
	if out, _, _, err := Put("a\nb\nc\n", h, 0); err != ErrEnd || out != "a\nb\nc\n" {
		t.Error(out, err)
	}
	if _, _, _, err := Put("full\n", Diff("", "new\n")[0], 0); err != ErrMiss {
		t.Error(err)
	}
	win := strings.ReplaceAll(a, "\n", "\r\n")
	h = Adapt(win, Diff(a, "one\ntwo\nTHREE\nfour\nfive\n")[0])
	if out, _, _, err := Put(win, h, 0); err != nil || out != strings.Replace(win, "three", "THREE", 1) {
		t.Error(out, err)
	}
}

func TestParse(t *testing.T) {
	fs, err := Parse("From somebody\n\n--- plain.txt\t2026-01-01\n+++ plain.txt\t2026-01-02\n@@ -1 +1 @@\n-a\n+b\n\\ No newline at end of file\ndiff --git a/run.sh b/run.sh\nnew file mode 100755\nindex 0000000..e69de29\ndiff --git a/old b/new\nsimilarity index 90%\nrename from old\nrename to new\n--- a/old\n+++ b/new\n@@ -1,2 +1,2 @@ func\n one\n-two\n+2\ndiff --git a/m b/m\nold mode 100644\nnew mode 100755\ndiff --git a/gone b/gone\ndeleted file mode 100644\n")
	if err != nil || len(fs) != 5 || fs[1].New != "run.sh" || fs[1].Old != "" || fs[1].Mode != "+x" || fs[2].Old != "old" || fs[2].New != "new" || fs[3].Mode != "+x" || fs[4].New != "" || fs[0].Old != "plain.txt" || fs[0].Hunks[0].Lines[1].Text != "b" {
		t.Fatal(err, fs)
	}
	for name, s := range map[string]string{
		"empty": "", "words": "hello\n", "cut off": "--- a/x\n+++ b/x\n@@ -1,3 +1,3 @@\n a\n-b\n", "wrong count": "--- a/x\n+++ b/x\n@@ -1,1 +1,1 @@\n-a\n-b\n+c\n",
		"link": "diff --git a/x b/x\nnew file mode 120000\n--- /dev/null\n+++ b/x\n@@ -0,0 +1 @@\n+/etc/passwd\n", "binary": "diff --git a/x b/x\nindex 1..2\nBinary files a/x and b/x differ\n", "copy": "diff --git a/x b/y\ncopy from x\ncopy to y\n",
		"no header": "@@ -1 +1 @@\n-a\n+b\n", "nothing": "--- a/x\n+++ b/x\n", "same": "--- a/x\n+++ b/x\n@@ -1 +1 @@\n a\n", "strange": "--- a/x\n+++ b/x\n@@ -1 +1 @@\n*a\n+b\n", "after the end": "--- a/x\n+++ b/x\n@@ -1,2 +1,3 @@\n a\n\\ No newline\n b\n+c\n",
		"two names": "diff --git a/x b/y\nrename from x\nrename to y\n--- a/x\n+++ b/z\n@@ -1 +1 @@\n-a\n+b\n", "no change": "diff --git a/x b/x\nindex 1..2\n",
	} {
		if fs, err := Parse(s); err == nil {
			t.Errorf("%s was read as %+v", name, fs)
		}
	}
}

func TestLargeAndStrange(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 1))
	big := []string{}
	for i := range 60000 {
		big = append(big, strings.Repeat("x", i%7)+string(rune('a'+r.IntN(26)))+strings.Repeat("y", r.IntN(9))+"\n")
	}
	at := time.Now()
	other := append([]string{}, big...)
	for i := 0; i < len(other); i += 11 {
		other[i] = "new " + other[i]
	}
	trip(t, strings.Join(big, ""), strings.Join(other, ""))
	trip(t, strings.Join(big, ""), "")
	r.Shuffle(len(other), func(i, j int) { other[i], other[j] = other[j], other[i] })
	trip(t, strings.Join(big, ""), strings.Join(other, ""))
	trip(t, strings.Repeat("z", 3<<20), strings.Repeat("z", 3<<20)+"!")
	trip(t, strings.Repeat("\n", 50000), strings.Repeat("\n\n", 50000))
	if d := time.Since(at); d > slow {
		t.Error("too slow:", d)
	}
}

// The patches have to work with other programs as well.
func TestWithGit(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	dir := t.TempDir()
	git := func(in string, args ...string) (string, error) {
		c := exec.Command("git", args...)
		c.Dir, c.Stdin = dir, strings.NewReader(in)
		b, err := c.CombinedOutput()
		return string(b), err
	}
	if o, err := git("", "init", "-q"); err != nil {
		t.Fatal(o)
	}
	for seed := range uint64(60) {
		r := rand.New(rand.NewPCG(seed, 3))
		a := text(r, 40)
		b := edited(r, a)
		if a == b || a == "" || b == "" {
			continue
		}
		p := filepath.Join(dir, "ä b.txt")
		if err := os.WriteFile(p, []byte(a), 0o600); err != nil {
			t.Fatal(err)
		}
		if o, err := git(Format([]File{{Old: "ä b.txt", New: "ä b.txt", Hunks: Diff(a, b)}}), "-c", "core.autocrlf=false", "apply", "--whitespace=nowarn", "-"); err != nil {
			t.Fatal(o)
		}
		if got, _ := os.ReadFile(p); string(got) != b {
			t.Fatalf("git made %q from %q, not %q", got, a, b)
		}
		// and the other way round: a patch written by git
		if err := os.WriteFile(p, []byte(a), 0o600); err != nil {
			t.Fatal(err)
		}
		_, _ = git("", "-c", "core.autocrlf=false", "add", "-A")
		_ = os.WriteFile(p, []byte(b), 0o600)
		o, err := git("", "-c", "core.autocrlf=false", "-c", "core.safecrlf=false", "diff", "--no-color")
		if err != nil {
			t.Fatal(o)
		}
		fs, err := Parse(o)
		if err != nil || len(fs) != 1 || fs[0].New != "ä b.txt" {
			t.Fatalf("%v %+v\n%s", err, fs, o)
		}
		if got := patched(t, a, fs[0].Hunks); got != b {
			t.Fatalf("%q", got)
		}
	}
}

func FuzzDiff(f *testing.F) {
	f.Add("a\nb\n", "a\nc")
	f.Add("a\r\n\r\n", "\n")
	f.Fuzz(func(t *testing.T, a, b string) {
		if IsText(a) && IsText(b) {
			trip(t, a, b)
		}
	})
}

func FuzzParse(f *testing.F) {
	f.Add(Format([]File{{Old: "a b", New: "ü", Mode: "+x", Hunks: Diff("a\nb", "b\n")}, {New: "n"}, {Old: "o"}}))
	f.Fuzz(func(t *testing.T, s string) {
		fs, err := Parse(s)
		if err != nil {
			return
		}
		again, err := Parse(Format(fs))
		if err != nil || !reflect.DeepEqual(fs, again) {
			t.Fatalf("%v\n%+v\n%+v\n%q", err, fs, again, Format(fs))
		}
	})
}
