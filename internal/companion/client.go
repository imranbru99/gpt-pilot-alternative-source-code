package companion

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/imranbru99/gpt-pilot-alternative-source-code/internal/change"
	"github.com/imranbru99/gpt-pilot-alternative-source-code/internal/patch"
	"github.com/imranbru99/gpt-pilot-alternative-source-code/internal/source"
	"github.com/imranbru99/gpt-pilot-alternative-source-code/internal/wire"
)

// Link is where a folder belongs to.
type Link struct {
	Server string `json:"server"`
	Key    string `json:"key"`
}

// Refusal is an answer of the server that says no.
type Refusal struct {
	Code int
	Say  string
}

func (r *Refusal) Error() string { return r.Say }

// Gone reports whether the companion was disconnected or its person has left the project.
func Gone(err error) bool {
	var r *Refusal
	return errors.As(err, &r) && (r.Code == 401 || r.Code == 403)
}

func refused(err error, code int) bool { var r *Refusal; return errors.As(err, &r) && r.Code == code }

// CheckServer makes sure the key is not sent readable over a network, unless somebody insists.
func CheckServer(s string, plain bool) (string, error) {
	u, err := url.Parse(strings.TrimRight(strings.TrimSpace(s), "/"))
	if err != nil || u.Host == "" || u.Scheme != "http" && u.Scheme != "https" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", errors.New("write the address of the server as https://cairn.example.org")
	}
	ip := net.ParseIP(u.Hostname())
	if u.Scheme == "http" && !plain && u.Hostname() != "localhost" && (ip == nil || !ip.IsLoopback()) {
		return "", errors.New("over http:// everybody on the way could read your key and your files. Use https://, or add --plain if you know the network is yours")
	}
	return u.String(), nil
}

type client struct {
	l Link
	h *http.Client
}

func newClient(l Link) *client {
	return &client{l, &http.Client{Timeout: 90 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
}

func (c *client) call(x context.Context, method, path string, in, out any) error {
	var body io.Reader
	switch v := in.(type) {
	case nil:
	case string:
		body = strings.NewReader(v)
	default:
		b, err := json.Marshal(v)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
	}
	r, err := http.NewRequestWithContext(x, method, c.l.Server+"/companion/v1/"+path, body)
	if err != nil {
		return err
	}
	r.Header.Set("Authorization", "Bearer "+c.l.Key)
	r.Header.Set("User-Agent", "cairn/"+wire.Version)
	res, err := c.h.Do(r)
	if err != nil {
		if u := (*url.Error)(nil); errors.As(err, &u) {
			err = u.Err
		}
		return fmt.Errorf("the server cannot be reached: %w", err)
	}
	defer func() { _ = res.Body.Close() }()
	b, err := io.ReadAll(io.LimitReader(res.Body, 8<<20))
	if err != nil {
		return fmt.Errorf("the answer of the server broke off: %w", err)
	}
	if res.StatusCode != 200 {
		e := struct {
			Error string `json:"error"`
		}{}
		if json.Unmarshal(b, &e) != nil || e.Error == "" {
			e.Error = fmt.Sprintf("the server answered with status %d", res.StatusCode)
		}
		return &Refusal{res.StatusCode, say(e.Error, 500)}
	}
	if s, ok := out.(*string); ok {
		*s = string(b)
		return nil
	}
	if out == nil {
		return nil
	}
	if err := json.Unmarshal(b, out); err != nil {
		return errors.New("the answer cannot be read. Is this the address of a Cairn server?")
	}
	return nil
}

// say makes a text from the server harmless for a terminal.
func say(s string, n int) string {
	s = strings.Join(strings.Fields(source.Plain(s)), " ")
	if r := []rune(s); len(r) > n {
		s = string(r[:n]) + "…"
	}
	return s
}

// Companion is a connected folder.
type Companion struct {
	f *Folder
	c *client
	// Out gets what is to be read by the person.
	Out io.Writer
	// Limit is how long a command may run.
	Limit time.Duration
	pause time.Duration
}

func (m *Companion) print(f string, a ...any) { _, _ = fmt.Fprintf(m.Out, f+"\n", a...) }

// Connect stores address and key after the server has answered.
func Connect(x context.Context, f *Folder, l Link, out io.Writer) (*Companion, error) {
	m := &Companion{f: f, c: newClient(l), Out: out, Limit: 10 * time.Minute, pause: 2 * time.Second}
	old := Link{}
	if err := f.load("link", &old); err == nil && old.Server == l.Server && old.Key == l.Key {
		return m, nil
	}
	w := wire.Welcome{}
	if err := m.c.call(x, "POST", "hello", wire.Hello{Version: wire.Version}, &w); err != nil {
		return nil, err
	}
	if _, err := f.root.Lstat(f.own("base")); err == nil {
		if err := f.root.Remove(f.own("base")); err != nil { // it belonged to another project
			return nil, err
		}
	}
	if err := f.save("link", l); err != nil {
		return nil, err
	}
	if _, err := f.root.Lstat(f.own("checks")); err != nil {
		if err := f.keep("checks", []byte(firstChecks)); err != nil {
			return nil, err
		}
	}
	m.print("Connected with “%s”.", say(w.Project, 120))
	return m, nil
}

// Load takes up the connection of a folder.
func Load(f *Folder, out io.Writer) (*Companion, error) {
	l := Link{}
	if err := f.load("link", &l); err != nil {
		return nil, errors.New("this folder is not connected. Begin with: cairn connect <address of the server>")
	}
	return &Companion{f: f, c: newClient(l), Out: out, Limit: 10 * time.Minute, pause: 2 * time.Second}, nil
}

func (m *Companion) hello(x context.Context) (wire.Welcome, []Command, error) {
	cs, err := m.f.checks()
	if err != nil {
		return wire.Welcome{}, nil, err
	}
	h := wire.Hello{Version: wire.Version, Checks: []wire.Check{}}
	for _, c := range cs {
		h.Checks = append(h.Checks, wire.Check{Name: c.Name, Command: c.Line})
	}
	w := wire.Welcome{}
	err = m.c.call(x, "POST", "hello", h, &w)
	return w, cs, err
}

func (m *Companion) base() wire.State {
	s := wire.State{}
	if m.f.load("base", &s) != nil || s.Files == nil {
		s = wire.State{Head: wire.Head{Hash: source.Tree{}.Hash()}, Files: source.Tree{}}
	}
	return s
}

// allowed are the files that may be sent although they seem to hold a secret.
func (m *Companion) allowed() []string {
	out := []string{}
	_ = m.f.load("with", &out)
	return out
}

func (m *Companion) scan(leave []string) (source.Tree, []Stays, error) {
	return m.f.Scan(leave, m.allowed(), m.base().Files)
}

func (m *Companion) tellLeft(left []Stays) {
	for i, l := range left {
		if i == 10 {
			m.print("  and %d more", len(left)-10)
			break
		}
		m.print("  stays here: %s, %s", source.Show(l.Path), l.Why)
	}
}

// Status says how the folder and the project stand to each other.
func (m *Companion) Status(x context.Context) error {
	w, cs, err := m.hello(x)
	if err != nil {
		return err
	}
	b := m.base()
	t, left, err := m.scan(w.Leave)
	if err != nil {
		return err
	}
	m.print("%s, state %d", say(w.Project, 120), w.Head.N)
	if w.Step != "" {
		m.print("Open step: %s", say(w.Step, 200))
	}
	switch {
	case t.Hash() == w.Head.Hash:
		m.print("Your files are the same.")
	case b.Head.Hash != w.Head.Hash && t.Hash() == b.Files.Hash():
		m.print("The project has moved on. Fetch it with: cairn pull")
	case b.Head.Hash != w.Head.Hash:
		m.print("The project has moved on, and you have changes of your own. Begin with: cairn pull")
	default:
		m.print("You have changes. Send them with cairn send, or propose them with cairn propose.")
	}
	for _, p := range differ(b.Files, t) {
		m.print("  %s", p)
	}
	m.tellLeft(left)
	names := []string{}
	for _, c := range cs {
		names = append(names, c.Name)
	}
	if len(names) == 0 {
		names = []string{"none yet, see .cairn/checks"}
	}
	m.print("Allowed checks: %s", strings.Join(names, ", "))
	return nil
}

func differ(a, b source.Tree) []string {
	out := []string{}
	for _, p := range b.Names() {
		if e, ok := a[p]; !ok {
			out = append(out, "new      "+p)
		} else if e.Hash != b[p].Hash || e.Exec != b[p].Exec {
			out = append(out, "changed  "+p)
		}
	}
	for _, p := range a.Names() {
		if _, ok := b[p]; !ok {
			out = append(out, "removed  "+p)
		}
	}
	if len(out) > 40 {
		out = append(out[:40], fmt.Sprintf("and %d more", len(out)-40))
	}
	return out
}

// Send makes the files of the folder the present state of the project.
func (m *Companion) Send(x context.Context, label string, with []string) error {
	w, _, err := m.hello(x)
	if err != nil {
		return err
	}
	if len(with) > 0 {
		if err := m.f.save("with", append(m.allowed(), with...)); err != nil {
			return err
		}
	}
	t, left, err := m.scan(w.Leave)
	if err != nil {
		return err
	}
	m.tellLeft(left)
	for _, l := range left {
		if _, ok := m.base().Files[l.Path]; ok { // without this it would look as if the file was removed
			return fmt.Errorf("%s belongs to the project, but cannot be sent as it is now", source.Show(l.Path))
		}
	}
	if len(t) == 0 {
		return errors.New("there is nothing to send in this folder")
	}
	if b := m.base(); b.Head.Hash != w.Head.Hash && t.Hash() != w.Head.Hash {
		return fmt.Errorf("the project is at state %d, and you have not seen it yet. Fetch it first with: cairn pull", w.Head.N)
	}
	at := map[string]string{}
	hs := []string{}
	for _, p := range t.Names() {
		if _, ok := at[t[p].Hash]; !ok {
			hs = append(hs, t[p].Hash)
		}
		at[t[p].Hash] = p
	}
	need := []string{}
	if err := m.c.call(x, "POST", "need", hs, &need); err != nil {
		return err
	}
	for _, h := range need {
		p, ok := at[h]
		if !ok {
			return errors.New("the server asked for something that was not offered")
		}
		b, err := m.f.read(p)
		if err != nil {
			return err
		}
		if source.Sum(b) != h {
			return fmt.Errorf("%s was changed while it was sent. Try again", p)
		}
		if err := m.c.call(x, "POST", "blob", b, nil); err != nil {
			return err
		}
	}
	r := wire.Sent{}
	if err := m.c.call(x, "POST", "states", wire.Send{Base: w.Head.Hash, Files: t, Label: label}, &r); err != nil {
		return err
	}
	if err := m.f.save("base", wire.State{Head: wire.Head{N: r.Head.N, Hash: t.Hash()}, Files: t}); err != nil {
		return err
	}
	if !r.Fresh {
		m.print("Nothing new. The project has exactly these files already.")
		return nil
	}
	m.print("Sent. State %d, files: %d, new to the server: %d.", r.Head.N, len(t), len(need))
	return nil
}

// Pull brings the present state of the project into the folder. A file that was changed on both sides is left alone
// and named, and then nothing at all is written. The names in theirs give up the changes made here, those in mine
// keep them.
func (m *Companion) Pull(x context.Context, theirs, mine []string) error {
	w, _, err := m.hello(x)
	if err != nil {
		return err
	}
	s := wire.State{}
	if err := m.c.call(x, "GET", "tree", nil, &s); err != nil {
		return err
	}
	// The server is not trusted with names: whatever could lead out of this folder, or into a folder of git or of
	// the companion itself, is refused here as well.
	if err := source.CheckNames(s.Files.Names()); err != nil {
		return fmt.Errorf("the project has a name that is not written here: %w", err)
	}
	for p := range s.Files {
		if source.Left(p, nil) {
			return fmt.Errorf("the project wants to write %s. Such files are never written by the companion", source.Show(p))
		}
	}
	b := m.base()
	t, _, err := m.f.Scan(w.Leave, []string{"**"}, b.Files)
	if err != nil {
		return err
	}
	type job struct {
		p, was string
		e      source.Entry
		drop   bool
	}
	jobs, both := []job{}, []string{}
	for _, p := range s.Files.Names() {
		e, l, old := s.Files[p], t[p], b.Files[p]
		switch {
		case l.Hash == e.Hash && l.Exec == e.Exec, old.Hash == e.Hash && old.Exec == e.Exec, source.Match(p, mine):
		case l.Hash != old.Hash && !source.Match(p, theirs):
			both = append(both, p)
		default:
			jobs = append(jobs, job{p: p, was: l.Hash, e: e})
		}
	}
	for _, p := range b.Files.Names() {
		l, here := t[p]
		if _, ok := s.Files[p]; ok || !here || source.Match(p, mine) {
			continue
		}
		if l.Hash != b.Files[p].Hash && !source.Match(p, theirs) {
			both = append(both, p)
			continue
		}
		jobs = append(jobs, job{p: p, was: l.Hash, drop: true})
	}
	if len(both) > 0 {
		m.print("Changed on both sides:")
		for _, p := range both {
			m.print("  %s", p)
		}
		return errors.New("nothing was written. Keep your version with cairn pull --mine <file>, or take the other one with cairn pull --theirs <file>")
	}
	data := map[string]string{}
	for _, j := range jobs { // everything is here before the first file is touched
		if _, ok := data[j.e.Hash]; j.drop || ok {
			continue
		}
		d := ""
		if err := m.c.call(x, "GET", "blob/"+j.e.Hash, nil, &d); err != nil {
			return err
		}
		if source.Sum(d) != j.e.Hash {
			return fmt.Errorf("the content of %s did not arrive as it should", j.p)
		}
		data[j.e.Hash] = d
	}
	for _, j := range jobs {
		room := false // a file that becomes a folder, or the other way round, is looked at when its time comes
		for _, k := range jobs {
			room = room || k.drop && (strings.HasPrefix(j.p, k.p+"/") || strings.HasPrefix(k.p, j.p+"/"))
		}
		if err := m.f.still(j.p, j.was); err != nil && !room {
			return err
		}
	}
	// removing first makes room when a file becomes a folder
	for _, drop := range []bool{true, false} {
		for _, j := range jobs {
			switch {
			case j.drop != drop:
			case drop:
				if err := m.f.drop(j.p, j.was); err != nil {
					return err
				}
				m.print("  removed  %s", j.p)
			default:
				if err := m.f.put(j.p, data[j.e.Hash], j.e.Exec, j.was); err != nil {
					return err
				}
				m.print("  written  %s", j.p)
			}
		}
	}
	if err := m.f.save("base", s); err != nil {
		return err
	}
	if len(jobs) == 0 {
		m.print("Nothing to do. The project is at state %d.", s.Head.N)
		return nil
	}
	m.print("Your folder is at state %d.", s.Head.N)
	return nil
}

// Propose makes a patch out of the changes in the folder. The files of the project stay as they are until somebody
// accepts it.
func (m *Companion) Propose(x context.Context, title, why string) error {
	w, _, err := m.hello(x)
	if err != nil {
		return err
	}
	b := m.base()
	if b.Head.Hash != w.Head.Hash {
		return fmt.Errorf("the project is at state %d, and you have not seen it yet. Fetch it first with: cairn pull", w.Head.N)
	}
	t, left, err := m.scan(w.Leave)
	if err != nil {
		return err
	}
	m.tellLeft(left)
	for _, l := range left { // a file that stays here now is not a removed file
		if e, ok := b.Files[l.Path]; ok {
			t[l.Path] = e
		}
	}
	at := map[string]string{}
	for p, e := range t {
		at[e.Hash] = p
	}
	cs, _, err := change.Compare(b.Files, t, func(h string) (string, error) {
		if p, ok := at[h]; ok {
			if d, err := m.f.read(p); err == nil && source.Sum(d) == h {
				return d, nil
			}
		}
		d := ""
		err := m.c.call(x, "GET", "blob/"+h, nil, &d)
		return d, err
	}, 1000)
	if err != nil {
		return err
	}
	fs, bin := change.AsPatch(cs)
	for _, p := range bin {
		m.print("  not in the patch, because it is not text: %s", source.Show(p))
	}
	if len(fs) == 0 {
		return errors.New("there is no change to propose")
	}
	r := wire.Proposed{}
	if err := m.c.call(x, "POST", "patches", wire.Proposal{Title: title, Why: why, Patch: patch.Format(fs)}, &r); err != nil {
		return err
	}
	m.print("Proposed: %s", say(r.Address, 300))
	if r.Note != "" {
		m.print("%s", say(r.Note, 500))
	}
	return nil
}
