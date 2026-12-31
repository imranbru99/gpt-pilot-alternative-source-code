package app

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/imranbru99/gpt-pilot-alternative-source-code/internal/change"
	"github.com/imranbru99/gpt-pilot-alternative-source-code/internal/patch"
	"github.com/imranbru99/gpt-pilot-alternative-source-code/internal/platform"
	"github.com/imranbru99/gpt-pilot-alternative-source-code/internal/source"
	"github.com/imranbru99/gpt-pilot-alternative-source-code/internal/trace"
)

func (s *service) modules() error {
	if err := s.a.AddResource(&platform.Resource{Key: "causes", Title: "Known causes", Singular: "known cause", Icon: "book", Write: "editor",
		Desc: "What your team has learned the hard way. When these words stand in the output of a failed check, the cause is shown first.",
		Fields: []platform.Field{
			{Name: "words", Label: "Words in the output", Type: "text", Required: true, List: true, Help: "Exactly as they stand there. Large and small letters do not matter."},
			{Name: "cause", Label: "Cause", Type: "textarea", Required: true, List: true},
			{Name: "remedy", Label: "What helps", Type: "textarea", Required: true},
		},
		Check: func(_ *ctx, r Row) error {
			r["words"], r["cause"], r["remedy"] = line(r.S("words"), 200), clean(r.S("cause"), 1000), clean(r.S("remedy"), 1000)
			if len(r.S("words")) < 4 {
				return userErr("Use at least four letters. Shorter words stand in every output.")
			}
			if r.S("cause") == "" || r.S("remedy") == "" {
				return userErr("Write down the cause and what helps.")
			}
			return nil
		}}); err != nil {
		return err
	}
	return s.a.AddResource(&platform.Resource{Key: "patterns", Title: "Step patterns", Singular: "step pattern", Icon: "layers", Write: "editor",
		Desc: "Steps that come up in every project. Choose one when you plan, and only fill in the rest.",
		Fields: []platform.Field{
			{Name: "name", Label: "Title of the step", Type: "text", Required: true, List: true},
			{Name: "aim", Label: "Aim", Type: "textarea", List: true},
			{Name: "proof", Label: "How it is checked", Type: "textarea"},
		},
		Check: func(_ *ctx, r Row) error {
			r["name"], r["aim"], r["proof"] = line(r.S("name"), 160), clean(r.S("aim"), 4000), clean(r.S("proof"), 2000)
			if r.S("name") == "" {
				return userErr("Give the step a title.")
			}
			return nil
		}})
}

func (s *service) starter(ws, _ int64) error {
	for _, r := range []Row{
		{"name": "Write a test that fails", "aim": "Show the fault or the missing function in one test, before anything is repaired.", "proof": "The new test fails, and only that one."},
		{"name": "Rename without changing anything", "aim": "One name, everywhere. No other change in the same step.", "proof": "All tests pass without having been touched."},
		{"name": "Bring one dependency up to date", "aim": "One package. Read what changed between the two versions and note it here.", "proof": "The build and all tests pass."},
	} {
		r["workspace_id"], r["created_at"] = ws, s.now()
		if _, err := s.a.DB.Insert("patterns", r); err != nil {
			return err
		}
	}
	return nil
}

func (s *service) seen(c *ctx, where string, args ...any) ([]Row, error) {
	a := append([]any{c.WSID(), c.Role == "owner", c.UID(), c.UID()}, args...)
	return s.a.DB.All("SELECT p.* FROM projects p WHERE p.workspace_id=? AND (? OR "+visible+") "+where, a...)
}

// mine is the first page after signing in: what waits for this person.
func (s *service) mine(c *ctx) (string, Row, error) {
	db, me := s.a.DB, c.UID()
	ps, err := s.seen(c, "AND p.status<>'closed' ORDER BY p.touched_at DESC LIMIT 30")
	if err != nil {
		return "", nil, err
	}
	type item struct{ What, Title, Project, Href string }
	todo := []item{}
	cards := []Row{}
	for _, p := range ps {
		w, err := s.whereWereWe(db, p, me)
		if err != nil {
			return "", nil, err
		}
		p["w"] = w
		if len(cards) < 6 {
			cards = append(cards, p)
		}
		if p.S("status") != "active" {
			continue
		}
		ks, err := db.All("SELECT k.*,d.name AS device FROM checks k JOIN companions d ON d.id=k.companion_id WHERE k.project_id=? AND k.status='waiting' AND d.user_id=?", p.I("id"), me)
		if err != nil {
			return "", nil, err
		}
		for _, k := range ks {
			todo = append(todo, item{"Say yes or no at “" + k.S("device") + "”", k.S("name"), p.S("title"), stepHref(k.I("step_id"))})
		}
		if w.Step == nil || !c.Can("editor") {
			continue
		}
		sid := w.Step.I("id")
		if w.Waiting > 0 {
			todo = append(todo, item{"Decide about " + plural(w.Waiting, "place"), w.Step.S("title"), p.S("title"), stepHref(sid)})
		}
		if n := len(w.Gates); w.Gates[n-1].Say == "A second person has looked at it" && !w.Gates[n-1].OK && w.Missing == 1 && !workers(db, sid)[me] {
			todo = append(todo, item{"Review the step", w.Step.S("title"), p.S("title"), stepHref(sid)})
		}
		if w.Trail != nil {
			todo = append(todo, item{"Follow the trail", w.Trail.S("title"), p.S("title"), trailHref(w.Trail.I("id"))})
		}
	}
	running, err := db.One("SELECT t.*,s.title,s.n FROM stints t JOIN steps s ON s.id=t.step_id JOIN projects p ON p.id=t.project_id WHERE t.user_id=? AND t.ended_at IS NULL AND p.workspace_id=?", me, c.WSID())
	if err != nil {
		return "", nil, err
	}
	return "desk", Row{"Title": "Where were we?", "Projects": cards, "Todo": todo, "Clock": running, "Now": s.now(), "Any": len(ps)}, nil
}

func number(s string) int64 { return (Row{"n": strings.TrimSpace(s)}).I("n") }

// openQuota keeps the number of open projects within the plan.
func (x *act) openQuota(ws Row) error {
	lim, ok := x.s.a.PlanOf(ws).Limits["projects"]
	if ok && lim >= 0 && x.Int("SELECT COUNT(*) FROM projects WHERE workspace_id=? AND status<>'closed'", ws.I("id")) >= lim {
		return userErr(fmt.Sprintf("Your plan includes %s. Close one, or move to a larger plan.", plural(lim, "open project")))
	}
	return nil
}

func (s *service) create(ws Row, uid int64, title, aim, leave string, private bool) (int64, error) {
	id := int64(0)
	title = line(title, 120)
	if title == "" {
		return 0, userErr("Give the project a name.")
	}
	err := s.change(uid, func(db store) (Row, error) {
		x := &act{store: db, s: s, uid: uid}
		if err := x.openQuota(ws); err != nil {
			return nil, err
		}
		var err error
		if id, err = db.Insert("projects", Row{"workspace_id": ws.I("id"), "user_id": uid, "title": title, "aim": clean(aim, 4000), "leave": clean(leave, 4000), "private": private, "touched_at": s.now(), "created_at": s.now()}); err != nil {
			return nil, err
		}
		return db.One("SELECT * FROM projects WHERE id=?", id)
	}, func(x *act) error { return x.log(0, "began the project", title) })
	return id, err
}

func upload(c *ctx, field string, most int64) ([]byte, string, error) {
	f, h, err := c.R.FormFile(field)
	if errors.Is(err, http.ErrMissingFile) || errors.Is(err, http.ErrNotMultipart) {
		return nil, "", nil
	}
	if err != nil {
		return nil, "", userErr("The file did not arrive. It may be too large for a page: up to 5 MB. The companion takes larger projects.")
	}
	defer func() { _ = f.Close() }()
	b, err := io.ReadAll(io.LimitReader(f, most+1))
	if err != nil || int64(len(b)) > most {
		return nil, "", userErr("The file is too large for a page: up to 5 MB. The companion takes larger projects.")
	}
	return b, h.Filename, nil
}

const mostUpload = 5 << 20

func (s *service) project(c *ctx) (Row, error) { return projectOf(s.a.DB, c, c.ID("id")) }

// page adds what every page of a project needs.
func (s *service) page(c *ctx, p Row, name string, d Row) error {
	d["P"], d["Lead"], d["Names"] = p, leads(c, p), s.names(c.WSID())
	d["Active"] = p.S("status") == "active"
	d["Write"] = p.S("status") == "active" && c.Can("editor")
	d["ModelOn"] = p.B("use_model") && s.model(c.WSID()).Ready()
	return c.Render(name, d)
}

func (s *service) projectRoutes() {
	a, db := s.a, s.a.DB
	a.Member("GET /app/projects", "viewer", func(c *ctx) error {
		ps, err := s.seen(c, "ORDER BY p.status='closed',p.touched_at DESC LIMIT 300")
		if err != nil {
			return err
		}
		for _, p := range ps {
			p["done"] = db.Int("SELECT COUNT(*) FROM steps WHERE project_id=? AND status='done'", p.I("id"))
			p["all"] = db.Int("SELECT COUNT(*) FROM steps WHERE project_id=? AND status<>'dropped'", p.I("id"))
			if st, _ := db.One("SELECT n,title FROM steps WHERE project_id=? AND status='open'", p.I("id")); st != nil {
				p["step"] = fmt.Sprintf("%d. %s", st.I("n"), st.S("title"))
			}
		}
		return c.Render("projects", Row{"Title": "Projects", "Projects": ps, "Names": s.names(c.WSID())})
	})
	a.Member("GET /app/projects/start", "editor", func(c *ctx) error {
		return c.Render("newproject", Row{"Title": "New project", "Always": source.Always})
	})
	a.Member("POST /app/projects", "editor", func(c *ctx) error {
		title := c.F("title")
		b, _, err := upload(c, "zip", mostUpload)
		if err != nil {
			return err
		}
		id, err := s.create(c.WS, c.UID(), title, c.F("aim"), c.R.FormValue("leave"), c.F("private") != "")
		if err != nil {
			return err
		}
		to := projectHref(id)
		if b != nil {
			n := 0
			var left []string
			err := s.write(c, id, func(x *act) error {
				if n, left, err = x.takeZip(b, c.F("outer") != "", "First files", 0); err != nil {
					return err
				}
				return x.log(0, "brought the files in", plural(int64(n), "file"))
			})
			if asUser(err) {
				return c.Fail(to, "The project is there, its files are not. "+err.Error())
			}
			if err != nil {
				return err
			}
			return c.Go(to, plural(int64(n), "file")+" are in. "+leftSay(left))
		}
		return c.Go(to, "The project is there. Bring its files in next.")
	})
	a.Member("GET /app/projects/{id}", "viewer", func(c *ctx) error {
		p, err := s.project(c)
		if err != nil {
			return err
		}
		id := p.I("id")
		w, err := s.whereWereWe(db, p, c.UID())
		if err != nil {
			return err
		}
		if err := s.visited(p, c.UID()); err != nil {
			return err
		}
		steps, err := db.All("SELECT * FROM steps WHERE project_id=? ORDER BY status='planned',CASE WHEN status='planned' THEN pos ELSE COALESCE(opened_at,ended_at,0) END,n", id)
		if err != nil {
			return err
		}
		for _, st := range steps {
			st["secs"] = Secs(secondsOf(db, st.I("id"), s.now()))
		}
		notes, err := db.All("SELECT r.*,s.n AS step_n FROM remarks r LEFT JOIN steps s ON s.id=r.step_id WHERE r.project_id=? ORDER BY r.kind='decision' DESC,r.id DESC LIMIT 40", id)
		if err != nil {
			return err
		}
		story, err := db.All("SELECT e.*,s.n AS step_n FROM story e LEFT JOIN steps s ON s.id=e.step_id WHERE e.project_id=? ORDER BY e.id DESC LIMIT 25", id)
		if err != nil {
			return err
		}
		pats, err := db.All("SELECT * FROM patterns WHERE workspace_id=? ORDER BY name LIMIT 50", c.WSID())
		if err != nil {
			return err
		}
		jobs, err := s.openJobs(p, 0, 0)
		if err != nil {
			return err
		}
		return s.page(c, p, "project", Row{"Title": p.S("title"), "W": w, "Steps": steps, "Notes": notes, "Story": story, "Patterns": pats, "Jobs": jobs, "Seconds": Secs(db.Int("SELECT SUM(COALESCE(ended_at,?)-started_at) FROM stints WHERE project_id=?", s.now(), id)), "Head": s.headOf(p)})
	})
	a.Member("POST /app/projects/{id}/steps", "editor", func(c *ctx) error {
		cost, ok := amount(c.F("cost"))
		if !ok {
			return userErr("Write the cost ceiling as an amount, for example 25 or 12.50.")
		}
		err := s.write(c, c.ID("id"), func(x *act) error {
			_, err := x.addStep(Plan{Title: c.F("title"), Aim: c.F("aim"), Proof: c.F("proof"), Minutes: number(c.F("minutes")), Cost: cost})
			return err
		})
		if err != nil {
			return err
		}
		return c.Go(projectHref(c.ID("id"))+"#plan", "Step planned.")
	})
	a.Member("POST /app/projects/{id}/notes", "editor", func(c *ctx) error {
		if err := s.do(c, c.ID("id"), func(x *act) error {
			if x.p.S("status") == "closed" {
				return isClosed
			}
			return x.remark(number(c.F("step")), c.F("kind"), c.F("text"))
		}); err != nil {
			return err
		}
		to := projectHref(c.ID("id")) + "#notes"
		if n := number(c.F("step")); n > 0 {
			to = stepHref(n) + "#notes"
		}
		return c.Go(to, "Written down.")
	})
	a.Member("POST /app/projects/{id}/pause", "editor", func(c *ctx) error {
		if err := s.write(c, c.ID("id"), func(x *act) error {
			if err := x.remark(0, "pause", c.F("text")); err != nil {
				return userErr("Write one sentence for whoever comes back: where did you stop, and what did you want to do next?")
			}
			if err := x.Run("UPDATE stints SET ended_at=? WHERE project_id=? AND ended_at IS NULL", s.now(), x.pid()); err != nil {
				return err
			}
			return x.Run("UPDATE projects SET status='paused' WHERE id=?", x.pid())
		}); err != nil {
			return err
		}
		return c.Go(projectHref(c.ID("id")), "Paused. The clocks are stopped, and your sentence greets whoever comes back.")
	})
	a.Member("POST /app/projects/{id}/resume", "editor", func(c *ctx) error {
		if err := s.do(c, c.ID("id"), func(x *act) error {
			if x.p.S("status") != "paused" {
				return userErr("This project is not paused.")
			}
			if err := x.Run("UPDATE projects SET status='active' WHERE id=?", x.pid()); err != nil {
				return err
			}
			if err := x.log(0, "resumed the project", ""); err != nil {
				return err
			}
			if st := x.Int("SELECT id FROM steps WHERE project_id=? AND status='open'", x.pid()); st > 0 {
				return x.clock(st, true)
			}
			return nil
		}); err != nil {
			return err
		}
		return c.Go(projectHref(c.ID("id")), "Welcome back.")
	})
	a.Member("POST /app/projects/{id}/close", "editor", func(c *ctx) error {
		if err := s.do(c, c.ID("id"), func(x *act) error {
			if !leads(c, x.p) {
				return platform.ErrForbidden
			}
			if x.p.S("status") == "closed" {
				if err := x.openQuota(c.WS); err != nil {
					return err
				}
				if err := x.Run("UPDATE projects SET status='active' WHERE id=?", x.pid()); err != nil {
					return err
				}
				return x.log(0, "opened the project again", "")
			}
			if x.Int("SELECT COUNT(*) FROM steps WHERE project_id=? AND status='open'", x.pid()) > 0 {
				return userErr("A step is still open. Finish it or put it away first.")
			}
			if err := x.Run("UPDATE projects SET status='closed' WHERE id=?", x.pid()); err != nil {
				return err
			}
			if err := x.Run("UPDATE jobs SET status='withdrawn',say='The project was closed.',ended_at=? WHERE project_id=? AND status='waiting'", s.now(), x.pid()); err != nil {
				return err
			}
			return x.log(0, "closed the project", "")
		}); err != nil {
			return err
		}
		return c.Go(projectHref(c.ID("id")), "Done.")
	})
	a.Member("POST /app/projects/{id}/delete", "editor", func(c *ctx) error {
		p, err := s.project(c)
		if err != nil {
			return err
		}
		if !leads(c, p) {
			return platform.ErrForbidden
		}
		if p.S("status") != "closed" {
			return userErr("Close the project first.")
		}
		if c.F("name") != p.S("title") {
			return userErr("Type the name of the project exactly as it is written.")
		}
		if _, err := db.Run("DELETE FROM projects WHERE id=? AND status='closed'", p.I("id")); err != nil {
			return err
		}
		c.Audit("project.delete", p.S("title"))
		return c.Go("/app/projects", "The project and all its files are deleted.")
	})
	a.Member("GET /app/projects/{id}/rules", "viewer", func(c *ctx) error {
		p, err := s.project(c)
		if err != nil {
			return err
		}
		ms, err := db.All("SELECT u.id,u.name,m.role,EXISTS(SELECT 1 FROM people x WHERE x.project_id=?1 AND x.user_id=u.id) AS has FROM members m JOIN users u ON u.id=m.user_id WHERE m.workspace_id=?2 ORDER BY u.name", p.I("id"), c.WSID())
		if err != nil {
			return err
		}
		return s.page(c, p, "rules", Row{"Title": p.S("title"), "People": ms, "Rate": hundredths(p.I("rate")), "Price": hundredths(p.I("price")), "MaxCost": hundredths(p.I("max_cost"))})
	})
	a.Member("POST /app/projects/{id}/rules", "editor", func(c *ctx) error {
		rate, ok1 := amount(c.F("rate"))
		price, ok2 := amount(c.F("price"))
		most, ok3 := amount(c.F("max_cost"))
		if !ok1 || !ok2 || !ok3 {
			return userErr("Write amounts like 25 or 12.50.")
		}
		in := c.R.Form["people"]
		if err := s.do(c, c.ID("id"), func(x *act) error {
			if !leads(c, x.p) {
				return platform.ErrForbidden
			}
			if x.p.S("status") == "closed" {
				return isClosed
			}
			t := line(c.F("title"), 120)
			if t == "" {
				return userErr("Give the project a name.")
			}
			on := func(k string) bool { return c.F(k) != "" }
			if err := x.Run("UPDATE projects SET title=?,aim=?,leave=?,private=?,need_review=?,need_run=?,most_lines=?,rate=?,use_model=?,price=?,max_requests=?,max_cost=? WHERE id=?",
				t, clean(c.F("aim"), 4000), clean(c.R.FormValue("leave"), 4000), on("private"), on("need_review"), on("need_run"), clamp(number(c.F("most_lines")), 0, 20000), clamp(rate, 0, 1000000), on("use_model"), clamp(price, 0, 1000000), clamp(number(c.F("max_requests")), 0, 100000), most, x.pid()); err != nil {
				return err
			}
			if err := x.Run("DELETE FROM people WHERE project_id=?", x.pid()); err != nil {
				return err
			}
			for _, u := range ids(in) {
				if err := x.Run("INSERT OR IGNORE INTO people(project_id,user_id) SELECT ?,user_id FROM members WHERE workspace_id=? AND user_id=?", x.pid(), x.p.I("workspace_id"), u); err != nil {
					return err
				}
			}
			return x.log(0, "changed the rules", "")
		}); err != nil {
			return err
		}
		return c.Go(projectHref(c.ID("id"))+"/rules", "Saved.")
	})
	s.fileRoutes()
	a.Member("GET /app/reader", "viewer", func(c *ctx) error {
		return c.Render("reader", Row{"Title": "Read an error", "Reading": trace.Reading{}})
	})
	a.Member("POST /app/reader", "viewer", func(c *ctx) error {
		out := clip(c.R.FormValue("output"), mostOutput)
		text, n := source.Mask(source.Plain(out))
		return c.Render("reader", Row{"Title": "Read an error", "Reading": s.readOutput(db, c.WSID(), text), "Output": text, "Masked": n, "Asked": true})
	})
}

func clip(s string, n int) string {
	if len(s) > n {
		return strings.ToValidUTF8(s[len(s)-n:], "")
	}
	return s
}

func leftSay(left []string) string {
	if len(left) == 0 {
		return ""
	}
	n := len(left)
	s := strings.Join(left[:min(n, 3)], "; ")
	if n > 3 {
		s += fmt.Sprintf("; and %d more", n-3)
	}
	return "Left out: " + s + "."
}

func (s *service) fileRoutes() {
	a, db := s.a, s.a.DB
	// stateFor finds the state a page is about: the present one, or the one in the address.
	stateFor := func(c *ctx) (Row, source.Tree, Row, error) {
		p, err := s.project(c)
		if err != nil {
			return nil, nil, nil, err
		}
		id := p.I("head")
		if n := number(c.F("state")); n > 0 {
			if id = db.Int("SELECT id FROM states WHERE project_id=? AND n=?", p.I("id"), n); id == 0 {
				return nil, nil, nil, platform.ErrNotFound
			}
		}
		t, st, err := treeOf(db, p.I("id"), id)
		return p, t, st, err
	}
	a.Member("GET /app/projects/{id}/files", "viewer", func(c *ctx) error {
		p, t, st, err := stateFor(c)
		if err != nil {
			return err
		}
		rs, err := db.All("SELECT path FROM released WHERE project_id=?", p.I("id"))
		if err != nil {
			return err
		}
		rel := map[string]bool{}
		for _, r := range rs {
			rel[r.S("path")] = true
		}
		ds, err := s.companionsOf(p)
		if err != nil {
			return err
		}
		return s.page(c, p, "files", Row{"Title": p.S("title"), "Folders": foldersOf(t, rel, c.F("q")), "State": st, "Now": st.I("id") == p.I("head"), "Q": c.F("q"), "Companions": ds, "Always": source.Always, "Step": db.Int("SELECT COUNT(*) FROM steps WHERE project_id=? AND status='open'", p.I("id"))})
	})
	a.Member("POST /app/projects/{id}/files", "editor", func(c *ctx) error {
		b, name, err := upload(c, "zip", mostUpload)
		if err != nil {
			return err
		}
		if b == nil {
			return userErr("Choose a ZIP file.")
		}
		n, left := 0, []string{}
		if err := s.write(c, c.ID("id"), func(x *act) error {
			step := x.Int("SELECT id FROM steps WHERE project_id=? AND status='open'", x.pid())
			if n, left, err = x.takeZip(b, c.F("outer") != "", "Uploaded "+name, step); err != nil {
				return err
			}
			return x.log(step, "uploaded files", plural(int64(n), "file")+" from "+name)
		}); err != nil {
			return err
		}
		return c.Go(projectHref(c.ID("id"))+"/files", plural(int64(n), "file")+" are in. "+leftSay(left))
	})
	a.Member("GET /app/projects/{id}/file", "viewer", func(c *ctx) error {
		p, t, st, err := stateFor(c)
		if err != nil {
			return err
		}
		path := c.R.FormValue("path")
		e, ok := t[path]
		if !ok {
			return platform.ErrNotFound
		}
		b, err := blobOf(db, p.I("id"), e.Hash)
		if err != nil {
			return err
		}
		if c.F("raw") != "" {
			return attach(c, path[strings.LastIndexByte(path, '/')+1:], "application/octet-stream", b)
		}
		d := Row{"Title": source.Show(path), "File": path, "Entry": e, "State": st, "Now": st.I("id") == p.I("head"), "Text": patch.IsText(b), "At": int(number(c.F("line"))), "Released": db.Int("SELECT COUNT(*) FROM released WHERE project_id=? AND path=?", p.I("id"), path) > 0, "Step": db.Int("SELECT id FROM steps WHERE project_id=? AND status='open'", p.I("id"))}
		if patch.IsText(b) {
			out := []DLine{}
			for i, l := range patch.Split(b) {
				if i >= 5000 {
					d["Cut"] = true
					break
				}
				s, no, cr := shown(patch.Line{Text: l})
				out = append(out, DLine{New: i + 1, Pre: s, NoEnd: no, CR: cr})
			}
			d["Lines"], d["Secrets"] = out, source.Find(b)
		}
		return s.page(c, p, "file", d)
	})
	a.Member("GET /app/projects/{id}/edit", "editor", func(c *ctx) error {
		p, t, _, err := stateFor(c)
		if err != nil {
			return err
		}
		step, err := db.One("SELECT * FROM steps WHERE project_id=? AND status='open'", p.I("id"))
		if err != nil {
			return err
		}
		if step == nil {
			return userErr("Open a step first, so that it is clear what the change is for.")
		}
		path, text := c.R.FormValue("path"), ""
		if e, ok := t[path]; ok {
			if text, err = blobOf(db, p.I("id"), e.Hash); err != nil {
				return err
			}
			if !patch.IsText(text) {
				return userErr("This file is not text and cannot be edited here.")
			}
		} else if path != "" {
			return platform.ErrNotFound
		}
		return s.page(c, p, "editfile", Row{"Title": "Propose a change", "File": path, "Text": text, "Step": step, "Fresh": path == "", "Head": p.I("head")})
	})
	a.Member("GET /app/projects/{id}/states", "viewer", func(c *ctx) error {
		p, err := s.project(c)
		if err != nil {
			return err
		}
		rs, err := db.All("SELECT e.id,e.n,e.parent,e.kind,e.label,e.files,e.size,e.user_id,e.created_at,s.n AS step_n,s.title AS step_title,e.step_id FROM states e LEFT JOIN steps s ON s.id=e.step_id WHERE e.project_id=? ORDER BY e.n DESC LIMIT 300", p.I("id"))
		if err != nil {
			return err
		}
		up := map[int64]int64{}
		for _, r := range rs {
			up[r.I("id")] = r.I("parent")
		}
		in := map[int64]bool{}
		for i := p.I("head"); i > 0 && !in[i]; i = up[i] {
			in[i] = true
		}
		for _, r := range rs {
			r["before"] = r.I("n") - 1
		}
		return s.page(c, p, "states", Row{"Title": p.S("title"), "States": rs, "Line": in})
	})
	a.Member("GET /app/projects/{id}/compare", "viewer", func(c *ctx) error {
		p, err := s.project(c)
		if err != nil {
			return err
		}
		from, to := number(c.F("from")), number(c.F("to"))
		one := func(n int64) (source.Tree, Row, error) {
			if n == 0 {
				return source.Tree{}, Row{"n": int64(0)}, nil
			}
			return treeOf(db, p.I("id"), db.Int("SELECT COALESCE((SELECT id FROM states WHERE project_id=? AND n=?),-1)", p.I("id"), n))
		}
		ta, sa, err := one(from)
		if err != nil {
			return err
		}
		tb, sb, err := one(to)
		if err != nil {
			return err
		}
		cs, cut, err := change.Compare(ta, tb, s.reader(db, p.I("id")), 60)
		if err != nil {
			return err
		}
		if c.F("as") == "patch" {
			fs, bin := change.AsPatch(cs)
			out := patch.Format(fs)
			for _, b := range bin {
				out = "# not in this patch, because it is not text: " + source.Show(b) + "\n" + out
			}
			return attach(c, fmt.Sprintf("%s-%d-%d.patch", fileName(p.S("title"), "project"), from, to), "text/x-diff; charset=utf-8", out)
		}
		return s.page(c, p, "compare", Row{"Title": p.S("title"), "From": sa, "To": sb, "Files": viewsOf(cs), "Cut": cut, "Href": fmt.Sprintf("%s/compare?from=%d&to=%d&as=patch", projectHref(p.I("id")), from, to)})
	})
	a.Member("POST /app/projects/{id}/restore", "editor", func(c *ctx) error {
		var r Row
		if err := s.write(c, c.ID("id"), func(x *act) (err error) {
			if h := number(c.F("head")); h > 0 && h != x.p.I("head") {
				return userErr("Somebody changed the files since you opened this page. Look at the list again.")
			}
			r, err = x.restore(number(c.F("state")))
			return err
		}); err != nil {
			return err
		}
		return c.Go(projectHref(c.ID("id"))+"/states", fmt.Sprintf("The files are as they were in state %d. The other states are still there.", r.I("n")))
	})
	a.Member("POST /app/projects/{id}/companions", "editor", func(c *ctx) error {
		key := ""
		if err := s.write(c, c.ID("id"), func(x *act) (err error) {
			key, err = x.addCompanion(c.F("name"))
			return err
		}); err != nil {
			return err
		}
		p, err := s.project(c)
		if err != nil {
			return err
		}
		c.W.Header().Set("Cache-Control", "no-store")
		return s.page(c, p, "newkey", Row{"Title": "Connect the companion", "Key": key, "Base": s.a.Cfg.BaseURL})
	})
	a.Member("POST /app/companions/{id}/disconnect", "viewer", func(c *ctx) error {
		pid := s.parentOf("companions", c.ID("id"))
		if err := s.do(c, pid, func(x *act) error { return x.disconnect(c.ID("id"), leads(c, x.p)) }); err != nil {
			return err
		}
		return c.Go(projectHref(pid)+"/files#companions", "Disconnected. Its key no longer works.")
	})
}

// viewsOf prepares differences for a page.
func viewsOf(cs []change.Change) []FileView {
	out := []FileView{}
	for _, c := range cs {
		v := FileView{Name: c.Name(), Old: c.Old, Add: c.Add, Del: c.Del}
		say := []string{}
		if o := opSay(Part{Op: c.Op, Old: c.Old, New: c.New, Exec: c.Exec}); o != "" {
			say = append(say, o)
		}
		if c.New != "" && c.Old != "" && c.Exec != c.Was {
			say = append(say, opSay(Part{Op: "mode", Exec: c.Exec}))
		}
		if c.Binary {
			say = append(say, "not text, so its lines are not shown")
		}
		v.Op = strings.Join(say, ", ")
		room := 1500
		for _, h := range c.Hunks {
			l := drawHunk(h)
			if room -= len(l); room < 0 {
				v.Op = strings.TrimPrefix(v.Op+", only the beginning is shown", ", ")
				break
			}
			v.Places = append(v.Places, Place{Lines: l})
		}
		out = append(out, v)
	}
	return out
}

func (s *service) companionsOf(p Row) ([]Row, error) {
	ds, err := s.a.DB.All("SELECT d.*,u.name AS who FROM companions d JOIN users u ON u.id=d.user_id WHERE d.project_id=? AND d.revoked_at IS NULL ORDER BY d.id", p.I("id"))
	for _, d := range ds {
		d["key"] = ""
		d["here"] = d.I("seen_at") > s.now()-60
		d["list"] = checksOf(d)
	}
	return ds, err
}

// attach sends a file to be saved. A browser never opens it as a page of this site.
func attach(c *ctx, name, kind, body string) error {
	h := c.W.Header()
	h.Set("Content-Type", kind)
	h.Set("Content-Disposition", "attachment; filename*=UTF-8''"+strings.ReplaceAll(url.QueryEscape(source.Show(name)), "+", "%20"))
	h.Set("X-Content-Type-Options", "nosniff")
	_, err := io.WriteString(c.W, body)
	return err
}

func (s *service) openJobs(p Row, step, trail int64) ([]Row, error) {
	js, err := s.a.DB.All("SELECT id,kind,status,say,result,sent,held,cost,guessed,created_at,patch_id,user_id FROM jobs WHERE project_id=? AND step_id=? AND trail_id=? ORDER BY id DESC LIMIT 5", p.I("id"), step, trail)
	if err != nil {
		return nil, err
	}
	out := []Row{}
	for i, j := range js {
		if st := j.S("status"); st == "waiting" || st == "running" || st == "ready" || i == 0 && (st == "failed" || st == "withdrawn" || st == "unclear") && s.now()-j.I("created_at") < 86400 {
			j["draft"] = draftOf(j)
			out = append(out, j)
		}
	}
	return out, nil
}
