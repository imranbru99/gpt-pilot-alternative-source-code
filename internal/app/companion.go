package app

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/imranbru99/gpt-pilot-alternative-source-code/internal/patch"
	"github.com/imranbru99/gpt-pilot-alternative-source-code/internal/platform"
	"github.com/imranbru99/gpt-pilot-alternative-source-code/internal/source"
	"github.com/imranbru99/gpt-pilot-alternative-source-code/internal/wire"
)

const keyStart = "cairn_"

func (x *act) addCompanion(name string) (string, error) {
	if name = line(name, 60); name == "" {
		return "", userErr("Give the companion a name, for example the name of your computer.")
	}
	if x.Int("SELECT COUNT(*) FROM companions WHERE project_id=? AND user_id=? AND revoked_at IS NULL", x.pid(), x.uid) >= 5 {
		return "", userErr("You have five companions in this project. Disconnect one you no longer use.")
	}
	key := keyStart + platform.Token(32)
	_, err := x.Insert("companions", Row{"workspace_id": x.p.I("workspace_id"), "project_id": x.pid(), "user_id": x.uid, "name": name, "key": platform.Hash(key), "created_at": x.s.now()})
	if err != nil {
		return "", err
	}
	return key, x.log(0, "connected a companion", name)
}

// disconnect ends a companion. Its key stops at once, and what it was asked to run is not run by anybody else.
func (x *act) disconnect(id int64, lead bool) error {
	d, err := x.One("SELECT * FROM companions WHERE id=? AND project_id=? AND revoked_at IS NULL", id, x.pid())
	if err != nil {
		return err
	}
	if d == nil || d.I("user_id") != x.uid && !lead {
		return platform.ErrNotFound
	}
	now := x.s.now()
	if err := x.Run("UPDATE companions SET revoked_at=? WHERE id=?", now, id); err != nil {
		return err
	}
	if err := x.Run("UPDATE checks SET status='withdrawn',say='The companion was disconnected before it took this check.',ended_at=? WHERE companion_id=? AND status='waiting'", now, id); err != nil {
		return err
	}
	if err := x.Run("UPDATE checks SET status='lost',say='The companion was disconnected while the command ran. Its result is not taken any more.',ended_at=? WHERE companion_id=? AND status='running'", now, id); err != nil {
		return err
	}
	return x.log(0, "disconnected a companion", d.S("name"))
}

func checksOf(d Row) []wire.Check {
	out := []wire.Check{}
	_ = json.Unmarshal([]byte(d.S("checks")), &out)
	return out
}

// ask puts a check on the list of a companion. Only its name is sent. The command stands in a file on that computer.
func (x *act) ask(step, companion int64, name string) error {
	if _, err := x.open(step); err != nil {
		return err
	}
	d, err := x.One("SELECT * FROM companions WHERE id=? AND project_id=? AND revoked_at IS NULL", companion, x.pid())
	if err != nil {
		return err
	}
	if d == nil {
		return userErr("Choose a check of a connected companion.")
	}
	i := slices.IndexFunc(checksOf(d), func(c wire.Check) bool { return c.Name == name })
	if i < 0 {
		return userErr("That computer does not allow a check with this name.")
	}
	n, err := x.Changed("INSERT OR IGNORE INTO checks(project_id,step_id,companion_id,user_id,kind,name,command,status,created_at) VALUES(?,?,?,?,'run',?,?,'waiting',?)", x.pid(), step, companion, x.uid, name, checksOf(d)[i].Command, x.s.now())
	if err != nil {
		return err
	}
	if n == 0 {
		return userErr("This companion has a check already. One at a time.")
	}
	x.notify(d.I("user_id"), "A check waits for your yes on “"+short(d.S("name"))+"”: "+name, stepHref(step))
	return x.log(step, "asked for a check", name+" on "+d.S("name"))
}

func (x *act) withdrawCheck(id int64) error {
	n, err := x.Changed("UPDATE checks SET status='withdrawn',say='Withdrawn before anybody took it.',ended_at=? WHERE id=? AND project_id=? AND status='waiting'", x.s.now(), id, x.pid())
	if err == nil && n == 0 {
		err = userErr("This check is not waiting any more.")
	}
	return err
}

// mate is a request of a companion: which one, whose, and for which project.
type mate struct {
	*ctx
	d, p Row
}

type conflict string

func (c conflict) Error() string { return string(c) }

// companion registers an address for companions. A companion is never worth more than its person: if they leave, lose
// their role or their seat in a private project, it stops with them.
func (s *service) companion(pattern string, h func(mate) error) {
	s.a.Mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
		c := &ctx{W: w, R: r, App: s.a}
		key, _ := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		var d Row
		if strings.HasPrefix(key, keyStart) {
			d, _ = s.a.DB.One("SELECT * FROM companions WHERE key=? AND revoked_at IS NULL", platform.Hash(key))
		}
		if d == nil {
			_ = c.JSON(401, Row{"error": "This companion is not connected, or it was disconnected."})
			return
		}
		p, _ := s.a.DB.One("SELECT p.* FROM projects p JOIN workspaces w ON w.id=p.workspace_id WHERE p.id=? AND w.status='active'", d.I("project_id"))
		if p == nil || !inProject(s.a.DB, p, d.I("user_id")) {
			_ = c.JSON(403, Row{"error": "The person of this companion can no longer work in this project."})
			return
		}
		if !s.a.Allow(fmt.Sprintf("companion:%d", d.I("id")), 1200, time.Minute) {
			_ = c.JSON(429, Row{"error": "Too many requests. Wait a minute."})
			return
		}
		if now := s.now(); now-d.I("seen_at") > 15 {
			_, _ = s.a.DB.Run("UPDATE companions SET seen_at=? WHERE id=?", now, d.I("id"))
		}
		err := h(mate{c, d, p})
		var u platform.UserError
		var no conflict
		switch {
		case err == nil:
		case errors.As(err, &no):
			_ = c.JSON(409, Row{"error": no.Error()})
		case errors.As(err, &u):
			_ = c.JSON(422, Row{"error": u.Error()})
		case errors.Is(err, platform.ErrNotFound):
			_ = c.JSON(404, Row{"error": "This is not there any more."})
		default:
			slog.Error("companion", "path", r.URL.Path, "err", err)
			_ = c.JSON(500, Row{"error": "Something went wrong on the server. It is written in its log."})
		}
	})
}

func (m mate) in(v any) error {
	if json.NewDecoder(m.R.Body).Decode(v) != nil {
		return userErr("The request cannot be read.")
	}
	return nil
}

// act changes the project in the name of the person, but only while the companion is still connected.
func (s *service) mateAct(m mate, fn func(*act) error) error {
	return s.own(m.d.I("user_id"), m.p.I("id"), func(x *act) error {
		if x.Int("SELECT COUNT(*) FROM companions WHERE id=? AND revoked_at IS NULL", m.d.I("id")) == 0 {
			return userErr("This companion was disconnected.")
		}
		if err := x.running(); err != nil {
			return err
		}
		return fn(x)
	})
}

func (s *service) headOf(p Row) wire.Head {
	r, _ := s.a.DB.One("SELECT n,hash FROM states WHERE id=(SELECT head FROM projects WHERE id=?)", p.I("id"))
	if r == nil {
		return wire.Head{Hash: source.Tree{}.Hash()}
	}
	return wire.Head{N: r.I("n"), Hash: r.S("hash")}
}

func (s *service) companionRoutes() {
	db := s.a.DB
	s.companion("POST /companion/v1/hello", func(m mate) error {
		in := wire.Hello{}
		if err := m.in(&in); err != nil {
			return err
		}
		cs := []wire.Check{}
		for _, c := range in.Checks {
			if wire.CheckName(c.Name) && len(cs) < 40 {
				cmd, _ := source.Mask(line(source.Plain(c.Command), 300))
				cs = append(cs, wire.Check{Name: c.Name, Command: cmd})
			}
		}
		j, err := json.Marshal(cs)
		if err != nil {
			return err
		}
		if string(j) != m.d.S("checks") || line(in.Version, 40) != m.d.S("version") {
			if _, err := db.Run("UPDATE companions SET checks=?,version=? WHERE id=?", string(j), line(in.Version, 40), m.d.I("id")); err != nil {
				return err
			}
			s.a.Hub.Publish(fmt.Sprintf("ws:%d", m.p.I("workspace_id")), "project", Row{"id": m.p.I("id")})
		}
		out := wire.Welcome{Project: m.p.S("title"), Status: m.p.S("status"), Head: s.headOf(m.p), Leave: source.Patterns(m.p.S("leave")), Address: s.a.Cfg.BaseURL + projectHref(m.p.I("id"))}
		if st, _ := db.One("SELECT n,title FROM steps WHERE project_id=? AND status='open'", m.p.I("id")); st != nil {
			out.Step = fmt.Sprintf("%d. %s", st.I("n"), st.S("title"))
		}
		return m.JSON(200, out)
	})
	s.companion("GET /companion/v1/tree", func(m mate) error {
		t, _, err := treeOf(db, m.p.I("id"), db.Int("SELECT head FROM projects WHERE id=?", m.p.I("id")))
		if err != nil {
			return err
		}
		return m.JSON(200, wire.State{Head: s.headOf(m.p), Files: t})
	})
	s.companion("GET /companion/v1/blob/{hash}", func(m mate) error {
		b, err := blobOf(db, m.p.I("id"), m.R.PathValue("hash"))
		if err != nil {
			return platform.ErrNotFound
		}
		m.W.Header().Set("Content-Type", "application/octet-stream")
		_, err = io.WriteString(m.W, b)
		return err
	})
	s.companion("POST /companion/v1/need", func(m mate) error {
		in := []string{}
		if err := m.in(&in); err != nil {
			return err
		}
		if len(in) > source.MostFiles {
			return userErr(fmt.Sprintf("A project holds up to %d files.", source.MostFiles))
		}
		out := []string{}
		for _, h := range in {
			if db.Int("SELECT COUNT(*) FROM blobs WHERE project_id=? AND hash=?", m.p.I("id"), h) == 0 {
				out = append(out, h)
			}
		}
		return m.JSON(200, out)
	})
	s.companion("POST /companion/v1/blob", func(m mate) error {
		b, err := io.ReadAll(io.LimitReader(m.R.Body, source.MostFile+1))
		if err != nil {
			return userErr("The file did not arrive as a whole.")
		}
		if len(b) > source.MostFile {
			return userErr("A file may have up to 2 MB.")
		}
		if db.Int("SELECT SUM(size) FROM blobs WHERE project_id=?", m.p.I("id")) > 20*source.MostTotal {
			return userErr("The earlier states of this project take up too much room. Begin a new project with the present files.")
		}
		h := source.Sum(string(b))
		if _, err := db.Run("INSERT OR IGNORE INTO blobs(project_id,hash,data,size) VALUES(?,?,?,?)", m.p.I("id"), h, b, len(b)); err != nil {
			return err
		}
		return m.JSON(200, Row{"hash": h})
	})
	s.companion("POST /companion/v1/states", func(m mate) error {
		in := wire.Send{}
		if err := m.in(&in); err != nil {
			return err
		}
		n, fresh := int64(0), false
		err := s.mateAct(m, func(x *act) error {
			if h := s.headIn(x); h.Hash != in.Base {
				return conflict(fmt.Sprintf("The project is at state %d now. Fetch it with “cairn pull” first, so that nobody's work is lost.", h.N))
			}
			leave := source.Patterns(x.p.S("leave"))
			if err := source.CheckNames(in.Files.Names()); err != nil {
				return userErr("This is not taken: " + err.Error() + ".")
			}
			for p, e := range in.Files {
				if source.Left(p, leave) {
					return userErr("“" + p + "” is on the list of files that stay away from this project.")
				}
				b, err := x.One("SELECT size FROM blobs WHERE project_id=? AND hash=?", x.pid(), e.Hash)
				if err != nil {
					return err
				}
				if b == nil {
					return userErr("The content of “" + p + "” has not arrived.")
				}
				e.Size = b.I("size")
				in.Files[p] = e
			}
			step := x.Int("SELECT id FROM steps WHERE project_id=? AND status='open'", x.pid())
			label := line(in.Label, 200)
			if label == "" {
				label = "Sent from " + m.d.S("name")
			}
			var err error
			if _, fresh, err = x.setState(in.Files, "companion", label, x.p.I("head"), step); err != nil || !fresh {
				return err
			}
			return x.log(step, "sent files", label)
		})
		if err != nil {
			return err
		}
		h := s.headOf(m.p)
		n = h.N
		return m.JSON(200, wire.Sent{Head: wire.Head{N: n, Hash: h.Hash}, Fresh: fresh})
	})
	s.companion("POST /companion/v1/patches", func(m mate) error {
		in := wire.Proposal{}
		if err := m.in(&in); err != nil {
			return err
		}
		id, note := int64(0), ""
		err := s.mateAct(m, func(x *act) error {
			step := x.Int("SELECT id FROM steps WHERE project_id=? AND status='open'", x.pid())
			if step == 0 {
				return userErr("No step is open. Open one first, so that it is clear what the change is for.")
			}
			ps, err := readPatch(in.Patch)
			if err != nil {
				return err
			}
			id, note, err = x.propose(step, Offer{Title: in.Title, Why: in.Why, Parts: ps})
			return err
		})
		if err != nil {
			return err
		}
		return m.JSON(200, wire.Proposed{Address: fmt.Sprintf("%s/app/patches/%d", s.a.Cfg.BaseURL, id), Note: note})
	})
	s.companion("GET /companion/v1/next", func(m mate) error {
		end := time.Now().Add(s.wait)
		for {
			k, err := db.One("SELECT k.*,s.n AS step_n,s.title,s.proof FROM checks k JOIN steps s ON s.id=k.step_id JOIN companions d ON d.id=k.companion_id WHERE k.companion_id=? AND k.status='waiting' AND d.revoked_at IS NULL LIMIT 1", m.d.I("id"))
			if err != nil {
				return err
			}
			if k != nil && m.p.S("status") == "active" {
				who := db.Int("SELECT COUNT(*) FROM users WHERE id=?", k.I("user_id"))
				name := "somebody"
				if u, _ := db.One("SELECT name FROM users WHERE id=?", k.I("user_id")); who > 0 && u != nil {
					name = u.S("name")
				}
				return m.JSON(200, wire.Next{Check: &wire.Ask{ID: k.I("id"), Name: k.S("name"), Step: fmt.Sprintf("%d. %s", k.I("step_n"), k.S("title")), By: name, Head: s.headOf(m.p)}})
			}
			if !time.Now().Before(end) {
				return m.JSON(200, wire.Next{})
			}
			select {
			case <-m.R.Context().Done():
				return nil
			case <-s.bg.Done():
				return m.JSON(200, wire.Next{})
			case <-time.After(400 * time.Millisecond):
			}
			if db.Int("SELECT COUNT(*) FROM companions WHERE id=? AND revoked_at IS NULL", m.d.I("id")) == 0 {
				return m.JSON(401, Row{"error": "This companion was disconnected."})
			}
		}
	})
	s.companion("POST /companion/v1/checks/{id}/take", func(m mate) error {
		in := wire.Take{}
		if err := m.in(&in); err != nil {
			return err
		}
		if len(in.Hash) != 64 {
			return userErr("The state of the files is missing.")
		}
		ticket := platform.Token(24)
		err := s.mateAct(m, func(x *act) error {
			st := x.Int("SELECT id FROM states WHERE project_id=? AND hash=? ORDER BY id DESC LIMIT 1", x.pid(), in.Hash)
			n, err := x.Changed("UPDATE checks SET status='running',ticket=?,state_id=?,hash=?,started_at=? WHERE id=? AND companion_id=? AND status='waiting'", platform.Hash(ticket), st, in.Hash, s.now(), m.ID("id"), m.d.I("id"))
			if err == nil && n == 0 {
				err = conflict("This check was taken or withdrawn already.")
			}
			return err
		})
		if err != nil {
			return err
		}
		return m.JSON(200, wire.Taken{Ticket: ticket})
	})
	s.companion("POST /companion/v1/checks/{id}/refuse", func(m mate) error {
		in := wire.No{}
		if err := m.in(&in); err != nil {
			return err
		}
		err := s.mateAct(m, func(x *act) error {
			say := line(in.Why, 300)
			if say == "" {
				say = "The answer at the computer was no."
			}
			n, err := x.Changed("UPDATE checks SET status='refused',say=?,ended_at=? WHERE id=? AND companion_id=? AND status='waiting'", say, s.now(), m.ID("id"), m.d.I("id"))
			if err != nil {
				return err
			}
			if n == 0 {
				return conflict("This check was taken or withdrawn already.")
			}
			k, err := x.One("SELECT * FROM checks WHERE id=?", m.ID("id"))
			if err != nil {
				return err
			}
			x.notify(k.I("user_id"), "The check “"+short(k.S("name"))+"” was refused", stepHref(k.I("step_id")))
			return x.log(k.I("step_id"), "check refused", k.S("name")+": "+say)
		})
		if err != nil {
			return err
		}
		return m.JSON(200, Row{"ok": true})
	})
	s.companion("POST /companion/v1/checks/{id}/result", func(m mate) error {
		in := wire.Result{}
		if err := m.in(&in); err != nil {
			return err
		}
		print, again := source.Sum(fmt.Sprintf("%d %d %q", in.Code, in.Millis, in.Output)), false
		// a result is taken even if the project was paused meanwhile: the command has run, and it is not run again
		err := s.own(m.d.I("user_id"), m.p.I("id"), func(x *act) error {
			k, err := x.One("SELECT k.* FROM checks k JOIN companions d ON d.id=k.companion_id WHERE k.id=? AND k.companion_id=? AND d.revoked_at IS NULL", m.ID("id"), m.d.I("id"))
			if err != nil {
				return err
			}
			if k == nil || k.S("ticket") == "" || k.S("ticket") != platform.Hash(in.Ticket) {
				return platform.ErrNotFound
			}
			if st := k.S("status"); st != "running" && st != "lost" {
				if again = k.S("print") == print; again {
					return nil
				}
				return conflict("A result for this check is stored already. The first one counts.")
			}
			if err := x.Run("UPDATE checks SET print=? WHERE id=?", print, k.I("id")); err != nil {
				return err
			}
			say := ""
			if in.TimedOut {
				say = "It was stopped because it took too long."
				if in.Code == 0 {
					in.Code = -1
				}
			}
			if k.S("status") == "lost" {
				say = strings.TrimSpace(say + " The answer came late, after the server had given up waiting.")
			}
			x.notify(k.I("user_id"), "The check “"+short(k.S("name"))+"” "+map[bool]string{true: "passed", false: "failed"}[in.Code == 0], stepHref(k.I("step_id")))
			return x.record(k, in.Code, in.Output, clamp(in.Hidden, 0, 1e6), in.Millis, say)
		})
		if err != nil {
			return err
		}
		return m.JSON(200, wire.Stored{Already: again})
	})
}

func (s *service) headIn(x *act) wire.Head {
	r, _ := x.One("SELECT n,hash FROM states WHERE id=?", x.p.I("head"))
	if r == nil {
		return wire.Head{Hash: source.Tree{}.Hash()}
	}
	return wire.Head{N: r.I("n"), Hash: r.S("hash")}
}

// readPatch reads a unified patch that somebody wrote or pasted.
func readPatch(s string) ([]Part, error) {
	if len(s) > 2<<20 {
		return nil, userErr("A patch may have up to 2 MB.")
	}
	if !patch.IsText(s) {
		return nil, userErr("This is not a text patch.")
	}
	fs, err := patch.Parse(s)
	if err != nil {
		return nil, userErr("This patch cannot be read: " + err.Error() + ".")
	}
	return partsOf(fs)
}
