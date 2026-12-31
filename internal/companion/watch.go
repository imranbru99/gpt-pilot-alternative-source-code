package companion

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/imranbru99/gpt-pilot-alternative-source-code/internal/source"
	"github.com/imranbru99/gpt-pilot-alternative-source-code/internal/wire"
)

// Asker reads answers from a person. What was typed before a question was asked does not count as its answer.
type Asker struct {
	lines chan string
	end   chan struct{}
}

// NewAsker listens to a terminal.
func NewAsker(r io.Reader) *Asker {
	a := &Asker{make(chan string), make(chan struct{})}
	go func() {
		s := bufio.NewScanner(r)
		for s.Scan() {
			select {
			case a.lines <- s.Text():
			default:
			}
		}
		close(a.end)
	}()
	return a
}

var errNobody = errors.New("nobody is here to say yes. Run cairn watch in a terminal")

func (a *Asker) ask(x context.Context) (string, error) {
	select {
	case l := <-a.lines:
		return strings.ToLower(strings.TrimSpace(l)), nil
	case <-a.end:
		return "", errNobody
	case <-x.Done():
		return "", x.Err()
	}
}

// sent is a check this computer has taken. It is written down before the command starts, so that after a power cut
// nobody has to guess, and nothing is run a second time.
type sent struct {
	ID     int64        `json:"id"`
	Name   string       `json:"name"`
	Done   bool         `json:"done"`
	Result *wire.Result `json:"result"`
}

// Watch waits for checks until the context ends.
func (m *Companion) Watch(x context.Context, a *Asker) error {
	free, err := m.f.lock()
	if err != nil {
		return err
	}
	defer free()
	w, cs, err := m.hello(x)
	if err != nil {
		return err
	}
	m.print("%s. Waiting for checks. Stop with Ctrl+C.", say(w.Project, 120))
	if len(cs) == 0 {
		m.print("No command is allowed yet. Write some into %s", m.f.own("checks"))
	}
	off, known := false, ""
	for x.Err() == nil {
		err := m.turn(x, a, &known)
		switch {
		case err == nil:
			if off {
				off = false
				m.print("The server is back.")
			}
			continue
		case x.Err() != nil:
			return nil
		case Gone(err), errors.Is(err, errNobody):
			return err
		}
		if !off {
			off = true
			m.print("%s. Trying again.", err)
		}
		select {
		case <-x.Done():
		case <-time.After(m.pause):
		}
	}
	return nil
}

func (m *Companion) turn(x context.Context, a *Asker, known *string) error {
	if err := m.resend(x); err != nil {
		return err
	}
	cs, err := m.f.checks()
	if err != nil {
		return err
	}
	if k := fmt.Sprint(cs); k != *known {
		if _, _, err := m.hello(x); err != nil {
			return err
		}
		*known = k
	}
	n := wire.Next{}
	if err := m.c.call(x, "GET", "next", nil, &n); err != nil || n.Check == nil {
		return err
	}
	return m.answer(x, a, *n.Check)
}

func (m *Companion) answer(x context.Context, a *Asker, k wire.Ask) error {
	no := func(why string) error {
		err := m.c.call(x, "POST", fmt.Sprintf("checks/%d/refuse", k.ID), wire.No{Why: why}, nil)
		if refused(err, 409) {
			return nil
		}
		return err
	}
	cs, err := m.f.checks() // as the file is now, not as it was when the server asked
	if err != nil {
		return err
	}
	var c *Command
	for i := range cs {
		if cs[i].Name == k.Name {
			c = &cs[i]
		}
	}
	if c == nil {
		m.print("The server asked for the check “%s”. It is not allowed here, so it was refused.", say(k.Name, 60))
		return no("There is no command with this name on that computer.")
	}
	m.print("\n%s asks for the check “%s”, step %s", say(k.By, 60), c.Name, say(k.Step, 160))
	m.print("  on your computer: %s", source.Show(c.Line))
	w, _, err := m.hello(x)
	if err != nil {
		return err
	}
	if t, _, err := m.scan(w.Leave); err != nil {
		return err
	} else if t.Hash() != w.Head.Hash {
		m.print("  Your files are not the same as state %d of the project. The result will say so.", w.Head.N)
	}
	_, _ = fmt.Fprint(m.Out, "Run it? Type yes: ")
	y, err := a.ask(x)
	if err != nil {
		return err
	}
	if y != "yes" {
		m.print("Not run.")
		return no("")
	}
	t, _, err := m.scan(w.Leave)
	if err != nil {
		return err
	}
	ticket := wire.Taken{}
	if err := m.c.call(x, "POST", fmt.Sprintf("checks/%d/take", k.ID), wire.Take{Hash: t.Hash()}, &ticket); err != nil {
		if refused(err, 409) || refused(err, 422) {
			m.print("%s Nothing was run.", err)
			return nil
		}
		return err
	}
	s := sent{ID: k.ID, Name: c.Name, Result: &wire.Result{Ticket: ticket.Ticket, Code: -1, Output: "The companion stopped while the command was running. How it ended is not known. It was not started again."}}
	file := fmt.Sprintf("sent/%d", k.ID)
	if err := m.f.save(file, s); err != nil {
		return err
	}
	r := m.run(x, *c)
	r.Ticket = ticket.Ticket
	s.Result, s.Done = &r, true
	if err := m.f.save(file, s); err != nil {
		return err
	}
	verb := "passed"
	if r.TimedOut {
		verb = "was stopped, it took too long,"
	} else if r.Code != 0 {
		verb = "failed"
	}
	m.print("It %s after %.1f s.", verb, float64(r.Millis)/1000)
	if r.Hidden > 0 {
		m.print("Hidden in what is sent, because it looked like a secret: %d×", r.Hidden)
	}
	return m.resend(x)
}

// resend delivers what the server has not confirmed yet.
func (m *Companion) resend(x context.Context) error {
	es, err := fs.ReadDir(m.f.root.FS(), m.f.own("sent"))
	if err != nil {
		return nil // nothing was ever sent
	}
	for _, e := range es {
		if e.IsDir() || strings.HasPrefix(e.Name(), "tmp-") {
			continue
		}
		s, name := sent{}, "sent/"+e.Name()
		if m.f.load(name, &s) != nil || s.Result == nil {
			_ = m.f.root.Remove(m.f.own(name))
			continue
		}
		err := m.c.call(x, "POST", fmt.Sprintf("checks/%d/result", s.ID), s.Result, nil)
		var r *Refusal
		switch {
		case err == nil:
		case errors.As(err, &r) && r.Code != 401 && r.Code != 403 && r.Code != 429 && r.Code < 500:
			m.print("The result of “%s” was not taken: %s", say(s.Name, 60), r)
		default:
			return err
		}
		if err := m.f.root.Remove(m.f.own(name)); err != nil {
			return err
		}
	}
	return nil
}

// ends keeps the first and the last part of an output of any length.
type ends struct {
	mu         sync.Mutex
	head, tail []byte
	gone       int64
}

const mostHead, mostTail = 40 << 10, 140 << 10

func (e *ends) Write(p []byte) (int, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	n := len(p)
	if k := min(mostHead-len(e.head), len(p)); k > 0 {
		e.head = append(e.head, p[:k]...)
		p = p[k:]
	}
	e.tail = append(e.tail, p...)
	if over := len(e.tail) - mostTail; over > mostTail {
		e.tail = append([]byte{}, e.tail[over:]...)
		e.gone += int64(over)
	}
	return n, nil
}

func (e *ends) String() string {
	e.mu.Lock()
	defer e.mu.Unlock()
	t, gone := e.tail, e.gone
	if over := len(t) - mostTail; over > 0 {
		t, gone = t[over:], gone+int64(over)
	}
	if gone == 0 {
		return string(e.head) + string(t)
	}
	// a cut may go through a secret, so the broken lines beside it are dropped
	h := string(e.head)
	h = h[:strings.LastIndexByte(h, '\n')+1]
	s := string(t)
	s = s[strings.IndexByte(s, '\n')+1:]
	return h + fmt.Sprintf("[%d bytes left out]\n", gone) + s
}

// secretsHere are values that must not leave this computer: from the environment, and from the .env files beside the
// code.
func (m *Companion) secretsHere() []string {
	out := []string{m.c.l.Key}
	take := func(l string) {
		k, v, ok := strings.Cut(strings.TrimPrefix(strings.TrimSpace(l), "export "), "=")
		v = strings.Trim(strings.TrimSpace(v), `"'`)
		if k = strings.ToUpper(k); !ok || len(v) < 6 || strings.HasPrefix(k, "#") {
			return
		}
		for _, w := range []string{"PASS", "SECRET", "TOKEN", "KEY", "CREDENTIAL", "AUTH", "DSN", "DATABASE_URL"} {
			if strings.Contains(k, w) && !strings.HasPrefix(v, "/") {
				out = append(out, v)
				return
			}
		}
	}
	for _, e := range os.Environ() {
		take(e)
	}
	es, _ := fs.ReadDir(m.f.root.FS(), ".")
	for _, e := range es {
		if n := strings.ToLower(e.Name()); e.Type().IsRegular() && (n == ".env" || strings.HasPrefix(n, ".env.")) && n != ".env.example" {
			if b, err := m.f.read(e.Name()); err == nil {
				for _, l := range strings.Split(b, "\n") {
					take(l)
				}
			}
		}
	}
	return out
}

func (m *Companion) run(x context.Context, c Command) wire.Result {
	t, stop := context.WithTimeout(x, m.Limit)
	defer stop()
	out := &ends{}
	p := exec.CommandContext(t, c.Args[0], c.Args[1:]...)
	p.Dir, p.Stdout, p.Stderr, p.WaitDelay = m.f.path, out, out, 3*time.Second
	group(p)
	at := time.Now()
	err := p.Run()
	r := wire.Result{Millis: time.Since(at).Milliseconds()}
	text := out.String()
	if e := (*exec.ExitError)(nil); errors.As(err, &e) {
		if r.Code = int64(e.ExitCode()); r.Code == 0 {
			r.Code = -1
		}
	} else if err != nil && !errors.Is(err, exec.ErrWaitDelay) {
		r.Code = -1
		text += "\nThe command could not be run: " + err.Error()
	}
	if errors.Is(t.Err(), context.DeadlineExceeded) {
		r.TimedOut, r.Code = true, -1
	} else if x.Err() != nil {
		r.Code = -1
		text += "\nThe person at the computer stopped it."
	}
	text, n := source.Mask(source.Plain(text), m.secretsHere()...)
	r.Output, r.Hidden = text, int64(n)
	return r
}
