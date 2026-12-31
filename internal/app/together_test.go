package app

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/imranbru99/gpt-pilot-alternative-source-code/internal/companion"
	"github.com/imranbru99/gpt-pilot-alternative-source-code/internal/source"
)

// These tests let the real companion talk to the real server, with a real folder between them.

type loud struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *loud) Write(p []byte) (int, error) { l.mu.Lock(); defer l.mu.Unlock(); return l.b.Write(p) }
func (l *loud) String() string              { l.mu.Lock(); defer l.mu.Unlock(); return l.b.String() }

func (g *rig) folder(key string) (string, *companion.Companion, *loud) {
	g.t.Helper()
	dir, out := g.t.TempDir(), &loud{}
	f, err := companion.Open(dir)
	g.ok(err)
	g.t.Cleanup(f.Close)
	m, err := companion.Connect(context.Background(), f, companion.Link{Server: g.web.URL, Key: key}, out)
	g.ok(err)
	return dir, m, out
}

func (g *rig) write(dir, name, text string) {
	g.t.Helper()
	g.ok(os.MkdirAll(filepath.Dir(filepath.Join(dir, name)), 0o755))
	g.ok(os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644))
}

func (g *rig) read(dir, name string) string {
	b, _ := os.ReadFile(filepath.Join(dir, name))
	return string(b)
}

func TestSendProposePull(t *testing.T) {
	g := newRig(t)
	x := context.Background()
	p := g.project(nil)
	key, _ := g.mate(p, g.ben)
	dir, m, out := g.folder(key)
	outside := filepath.Join(t.TempDir(), "outside")
	g.ok(os.WriteFile(outside, []byte("outside"), 0o600))
	g.write(dir, "a.txt", "one\r\ntwo")
	g.write(dir, "d/b.txt", "b\n")
	g.write(dir, ".env", "DB_PASSWORD=very-secret-1")
	g.write(dir, "node_modules/x/y.js", "x")
	g.write(dir, "keys.txt", "AKIAIOSFODNN7EXAMPLE")
	g.ok(os.Symlink(outside, filepath.Join(dir, "link")))
	g.ok(m.Send(x, "first", nil))
	g.is("files", g.files(p), map[string]string{"a.txt": "one\r\ntwo", "d/b.txt": "b\n"})
	if !strings.Contains(out.String(), "keys.txt") || !strings.Contains(out.String(), "link") {
		t.Fatal(out)
	}
	// a file of the project in which a secret turns up is neither sent nor taken for a removed one
	g.write(dir, "d/b.txt", "AKIAIOSFODNN7EXAMPLE")
	g.no(m.Send(x, "", nil), "cannot be sent")
	g.ok(m.Send(x, "", []string{"d/b.txt"}))
	g.is("allowed by name", g.files(p)["d/b.txt"], "AKIAIOSFODNN7EXAMPLE")
	g.write(dir, "d/b.txt", "b\n")
	g.ok(m.Send(x, "", nil))
	// propose
	g.no(m.Propose(x, "t", ""), "no change")
	g.write(dir, "a.txt", "one\r\n2")
	g.no(m.Propose(x, "t", ""), "No step is open")
	st := g.step(p)
	g.ok(m.Propose(x, "Two", ""))
	g.is("untouched", g.files(p)["a.txt"], "one\r\ntwo")
	id := g.s.a.DB.Int("SELECT MAX(id) FROM patches")
	g.ok(g.s.own(g.ann, p, func(x *act) error {
		_, err := x.accept(id, []int64{g.s.a.DB.Int("SELECT id FROM parts WHERE patch_id=?", id)})
		return err
	}))
	g.is("accepted", g.files(p)["a.txt"], "one\r\n2")
	g.ok(m.Send(x, "", nil)) // the folder holds the new state already
	g.is("no new state", g.s.a.DB.Int("SELECT COUNT(*) FROM states WHERE step_id=?", st), 1)
}

func TestPull(t *testing.T) {
	g := newRig(t)
	x := context.Background()
	p := g.project(map[string]string{"a": "1\n", "b": "1\n", "gone": "1\n", "dir/f": "1\n"})
	key, _ := g.mate(p, g.ben)
	dir, m, _ := g.folder(key)
	put := func(f map[string]string) {
		t.Helper()
		g.ok(g.s.own(g.ann, p, func(x *act) error { return g.put(x, f) }))
	}
	g.write(dir, "own", "mine")
	g.ok(m.Pull(x, nil, nil))
	g.is("a", g.read(dir, "a"), "1\n")
	g.write(dir, "b", "local\n")
	put(map[string]string{"a": "2\n", "b": "1\n", "dir": "a file now\n"})
	g.ok(m.Pull(x, nil, nil))
	g.is("all", g.read(dir, "a")+g.read(dir, "b")+g.read(dir, "gone")+g.read(dir, "dir")+g.read(dir, "own"), "2\nlocal\na file now\nmine")
	put(map[string]string{"a": "3\n", "b": "theirs\n", "dir": "a file now\n"})
	g.no(m.Pull(x, nil, nil), "nothing was written")
	g.is("nothing", g.read(dir, "a")+g.read(dir, "b"), "2\nlocal\n")
	g.no(m.Send(x, "", nil), "not seen it yet")
	g.ok(m.Pull(x, []string{"b"}, nil))
	g.is("theirs", g.read(dir, "a")+g.read(dir, "b"), "3\ntheirs\n")
	put(map[string]string{"a": "4\n", "b": "again\n", "dir": "a file now\n"})
	g.write(dir, "b", "local\n")
	g.ok(m.Pull(x, nil, []string{"b"}))
	g.is("mine", g.read(dir, "a")+g.read(dir, "b"), "4\nlocal\n")
	// a link in the way is not followed
	out := t.TempDir()
	g.ok(os.Symlink(out, filepath.Join(dir, "l")))
	put(map[string]string{"a": "5\n", "b": "again\n", "dir": "a file now\n", "l/x": "escaped\n"})
	g.no(m.Pull(x, nil, []string{"b"}), "link")
	g.is("outside", g.read(out, "x"), "")
	g.is("nothing at all", g.read(dir, "a"), "4\n")
}

func TestHostileServerNames(t *testing.T) {
	g := newRig(t)
	p := g.project(map[string]string{"a": "1\n"})
	key, _ := g.mate(p, g.ben)
	for _, n := range []string{"../x", ".git/hooks/pre-commit", ".cairn/checks", "/tmp/x", ".GIT/config", "a/../../b"} {
		dir, m, _ := g.folder(key)
		g.ok(g.s.own(g.ann, p, func(x *act) error { // straight into the database, past every check of the server
			e, err := x.keep("evil: rm\n")
			if err != nil {
				return err
			}
			b, err := packTree(source.Tree{n: e})
			if err != nil {
				return err
			}
			return x.Run("UPDATE states SET tree=? WHERE id=?", b, x.p.I("head"))
		}))
		if m.Pull(context.Background(), []string{"**"}, nil) == nil {
			t.Errorf("%s was written", n)
		}
		es, _ := os.ReadDir(dir)
		g.is("files of "+n, len(es), 1)
	}
}

func TestWatch(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses sh")
	}
	g := newRig(t)
	p := g.project(map[string]string{"a": "1\n"})
	st := g.step(p)
	key, dev := g.mate(p, g.ben)
	dir, m, out := g.folder(key)
	g.ok(m.Pull(context.Background(), nil, nil))
	g.write(dir, ".env", "DB_PASSWORD=very-secret-1")
	g.write(dir, ".cairn/run.sh", "echo ran >> .cairn/count\nprintf 'a \\033[31mred\\033[0m very-secret-1\\n'\nexit 3\n")
	g.write(dir, ".cairn/slow.sh", "sleep 60 &\necho $! > .cairn/child\nwait\n")
	g.write(dir, ".cairn/checks", "test: sh .cairn/run.sh \"two words\"\nslow: sh .cairn/slow.sh\n")
	m.Limit = 700 * time.Millisecond
	r, w := io.Pipe()
	x, stop := context.WithCancel(context.Background())
	done := make(chan error)
	go func() { done <- m.Watch(x, companion.NewAsker(r)) }()
	until := func(what string, f func() bool) {
		t.Helper()
		for range 400 {
			if f() {
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
		t.Fatalf("%s did not happen\n%s", what, out)
	}
	last := func() Row { r, _ := g.s.a.DB.One("SELECT * FROM checks ORDER BY id DESC LIMIT 1"); return r }
	ask := func(n string) {
		t.Helper()
		at := strings.Count(out.String(), "Type yes")
		until("the list of checks", func() bool {
			return g.s.own(g.ann, p, func(x *act) error { return x.ask(st, dev, n) }) == nil
		})
		until("the question", func() bool { return strings.Count(out.String(), "Type yes") > at })
		time.Sleep(50 * time.Millisecond)
	}
	// a yes that was typed before the question does not count
	_, _ = io.WriteString(w, "yes\nyes\n")
	ask("test")
	time.Sleep(200 * time.Millisecond)
	g.is("still waiting", last().S("status"), "waiting")
	g.is("not run", g.read(dir, ".cairn/count"), "")
	_, _ = io.WriteString(w, "no\n")
	until("the refusal", func() bool { return last().S("status") == "refused" })
	g.is("not run", g.read(dir, ".cairn/count"), "")
	ask("test")
	_, _ = io.WriteString(w, "yes\n")
	until("the result", func() bool { return last().S("status") == "failed" })
	g.is("once", g.read(dir, ".cairn/count"), "ran\n")
	g.is("code", last().I("code"), 3)
	if o := last().S("output"); strings.Contains(o, "very-secret") || strings.Contains(o, "\x1b") || !strings.Contains(o, "a red") {
		t.Fatalf("output %q", o)
	}
	ask("slow")
	_, _ = io.WriteString(w, "yes\n")
	until("the time limit", func() bool { return last().S("status") == "failed" })
	until("the end of the child", func() bool {
		b, err := os.ReadFile("/proc/" + strings.TrimSpace(g.read(dir, ".cairn/child")) + "/stat")
		return err != nil || strings.Contains(string(b), ") Z ")
	})
	// a second watch in the same folder
	g.no(func() error {
		f, err := companion.Open(dir)
		g.ok(err)
		defer f.Close()
		n, err := companion.Load(f, io.Discard)
		g.ok(err)
		return n.Watch(x, companion.NewAsker(strings.NewReader("")))
	}(), "already")
	g.ok(g.s.own(g.ben, p, func(x *act) error { return x.disconnect(dev, false) }))
	select {
	case err := <-done:
		g.no(err, "disconnected")
	case <-time.After(8 * time.Second):
		t.Fatal("it did not notice that it was disconnected")
	}
	stop()
}

// A result that could not be delivered is sent later, and the command does not run a second time.
func TestResultAfterPowerCut(t *testing.T) {
	g := newRig(t)
	p := g.project(map[string]string{"a": "1\n"})
	st := g.step(p)
	key, dev := g.mate(p, g.ben)
	dir, m, _ := g.folder(key)
	g.write(dir, ".cairn/checks", "test: false\n")
	g.ok(m.Status(context.Background()))
	g.ok(g.s.own(g.ann, p, func(x *act) error { return x.ask(st, dev, "test") }))
	k := g.s.a.DB.Int("SELECT MAX(id) FROM checks")
	_, tk := g.call(key, "POST", fmt.Sprintf("checks/%d/take", k), map[string]string{"hash": strings.Repeat("a", 64)})
	g.write(dir, fmt.Sprintf(".cairn/sent/%d", k), fmt.Sprintf(`{"id":%d,"name":"test","result":{"ticket":%q,"code":-1,"output":"cut"}}`, k, tk["ticket"]))
	x, stop := context.WithTimeout(context.Background(), 700*time.Millisecond)
	defer stop()
	r, _ := io.Pipe()
	g.ok(m.Watch(x, companion.NewAsker(r)))
	g.is("told", g.s.a.DB.Int("SELECT COUNT(*) FROM checks WHERE id=? AND status='failed' AND output LIKE 'cut%'", k), 1)
	es, _ := os.ReadDir(filepath.Join(dir, ".cairn/sent"))
	g.is("nothing left to send", len(es), 0)
}
