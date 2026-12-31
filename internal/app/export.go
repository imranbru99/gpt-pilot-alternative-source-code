package app

import (
	"archive/zip"
	"bytes"
	"fmt"
	"io/fs"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/imranbru99/gpt-pilot-alternative-source-code/internal/patch"
	"github.com/imranbru99/gpt-pilot-alternative-source-code/internal/platform"
	"github.com/imranbru99/gpt-pilot-alternative-source-code/internal/source"
)

// mdLine writes a text that somebody typed as one line of Markdown in which nothing is markup.
func mdLine(s string) string {
	var b strings.Builder
	s = source.Show(strings.Join(strings.Fields(s), " "))
	for i, r := range s {
		before, after := s[:i], s[i+utf8.RuneLen(r):]
		switch {
		case strings.ContainsRune("\\`*_[]<>#|~&@", r),
			strings.ContainsRune("+-=", r) && i == 0,                                           // a list, or the line under a heading
			strings.ContainsRune(".)", r) && i > 0 && strings.Trim(before, "0123456789") == "", // a numbered list
			r == '.' && i >= 3 && strings.EqualFold(s[i-3:i], "www"),                           // addresses become links by themselves
			r == ':' && after != "" && after[0] != ' ':
			b.WriteByte('\\')
		}
		b.WriteRune(r)
	}
	return b.String()
}

// mdText keeps the paragraphs of a text.
func mdText(s string) string {
	out := []string{}
	for _, l := range strings.Split(strings.ReplaceAll(s, "\r", ""), "\n") {
		if l = mdLine(l); l != "" {
			out = append(out, l)
		}
	}
	return strings.Join(out, "\n\n")
}

// mdCode puts a text into a fence that it cannot close by itself.
func mdCode(s, lang string) string {
	f := "```"
	for strings.Contains(s, f) {
		f += "`"
	}
	return f + lang + "\n" + strings.TrimRight(source.ShowText(s), "\n") + "\n" + f + "\n"
}

func stampOf(at int64) string { return time.Unix(at, 0).UTC().Format("2006-01-02 15:04") }

// report writes the logbook of a project, or of one step, as Markdown.
func (s *service) report(p Row, step int64, since int64) (string, error) {
	db, id := s.a.DB, p.I("id")
	names := s.names(p.I("workspace_id"))
	who := func(uid int64) string {
		if n := names[uid]; n != "" {
			return mdLine(n)
		}
		return "the program"
	}
	var b strings.Builder
	w := func(f string, a ...any) { fmt.Fprintf(&b, f, a...) }
	w("# %s\n\n", mdLine(p.S("title")))
	if p.S("aim") != "" {
		w("%s\n\n", mdText(p.S("aim")))
	}
	w("Written %s UTC. ", stampOf(s.now()))
	if since > 0 {
		w("It covers what happened since %s UTC. ", stampOf(since))
	}
	h := s.headOf(p)
	w("The files are at state %d.\n\n", h.N)
	q, args := "SELECT * FROM steps WHERE project_id=? AND (?2=0 OR id=?2) ORDER BY status='planned',COALESCE(opened_at,ended_at,0),pos", []any{id, step}
	if since > 0 {
		q = "SELECT * FROM steps WHERE project_id=?1 AND (?2=0 OR id=?2) AND (status='open' OR id IN (SELECT step_id FROM story WHERE project_id=?1 AND created_at>=?3)) ORDER BY status='planned',COALESCE(opened_at,ended_at,0),pos"
		args = append(args, since)
	}
	ss, err := db.All(q, args...)
	if err != nil {
		return "", err
	}
	total := int64(0)
	w("| Step | State | Time | Cost |\n| --- | --- | --- | --- |\n")
	for _, st := range ss {
		sec := secondsOf(db, st.I("id"), s.now())
		total += sec
		w("| %d\\. %s | %s | %s | %s |\n", st.I("n"), mdLine(st.S("title")), st.S("status"), sayTime(sec), dollars(costOf(db, p, st, s.now())))
	}
	w("\nTime in these steps: %s.\n\n", sayTime(total))
	for _, st := range ss {
		if st.S("status") == "planned" {
			continue
		}
		sid := st.I("id")
		w("## Step %d: %s\n\n", st.I("n"), mdLine(st.S("title")))
		if st.S("aim") != "" {
			w("%s\n\n", mdText(st.S("aim")))
		}
		if st.S("proof") != "" {
			w("**How it is checked:** %s\n\n", mdLine(st.S("proof")))
		}
		ps, err := s.patchesOf(db, sid)
		if err != nil {
			return "", err
		}
		if len(ps) > 0 {
			w("### Patches\n\n")
			for i := len(ps) - 1; i >= 0; i-- {
				v := ps[i]
				by := who(v.I("user_id"))
				if v.B("by_model") {
					by = "the model"
				}
				w("- %s, by %s: %d accepted, %d refused, %d open", mdLine(v.S("title")), by, v.In, v.No, v.Waiting)
				if v.Back > 0 {
					w(", %d taken back", v.Back)
				}
				w(" (%s; \\+%d −%d lines)\n", mdLine(v.Files), v.Add, v.Del)
				if v.S("why") != "" {
					w("  %s\n", mdLine(v.S("why")))
				}
			}
			w("\n")
		}
		ks, err := db.All("SELECT * FROM checks WHERE step_id=? AND status<>'withdrawn' ORDER BY id", sid)
		if err != nil {
			return "", err
		}
		if len(ks) > 0 {
			w("### Checks\n\n")
			for _, k := range ks {
				w("- %s UTC, %s: **%s**", stampOf(k.I("created_at")), mdLine(k.S("name")), k.S("status"))
				if r := readingOf(k.S("reading")).Say(); r != "" {
					w(". %s", mdLine(r))
				}
				if k.S("say") != "" {
					w(". %s", mdLine(k.S("say")))
				}
				w("\n")
			}
			w("\n")
			if k := ks[len(ks)-1]; k.S("status") == "failed" && k.S("output") != "" {
				w("The last output:\n\n%s\n", mdCode(source.Shorten(k.S("output"), 6000), "text"))
			}
		}
		ts, err := db.All("SELECT * FROM trails WHERE step_id=? ORDER BY id", sid)
		if err != nil {
			return "", err
		}
		for _, t := range ts {
			w("### Trail: %s\n\n", mdLine(t.S("title")))
			cs, err := db.All("SELECT * FROM clues WHERE trail_id=? ORDER BY id", t.I("id"))
			if err != nil {
				return "", err
			}
			for _, k := range cs {
				say := map[string]string{"out": "ruled out", "cause": "this was it", "yes": "spoke for it", "no": "spoke against it", "none": "showed nothing", "open": "open"}[k.S("status")]
				w("- %s: %s", clueName[k.S("kind")], mdLine(k.S("text")))
				if k.S("kind") != "seen" {
					w(" (%s)", say)
				}
				if k.S("result") != "" {
					w(". %s", mdLine(k.S("result")))
				}
				w("\n")
			}
			if t.S("cause") != "" {
				w("\n**Cause:** %s\n", mdLine(t.S("cause")))
			}
			if t.S("repair") != "" {
				w("\n**Repair:** %s\n", mdLine(t.S("repair")))
			}
			w("\n")
		}
		rs, err := db.All("SELECT r.*,e.n FROM reviews r JOIN states e ON e.id=r.state_id WHERE r.step_id=? ORDER BY r.id", sid)
		if err != nil {
			return "", err
		}
		for _, r := range rs {
			w("**Review** by %s of state %d: %s. %s\n\n", who(r.I("user_id")), r.I("n"), map[string]string{"good": "good", "changes": "asks for changes"}[r.S("verdict")], mdLine(r.S("text")))
		}
		if st.S("outcome") != "" {
			w("**Outcome:** %s\n\n", mdLine(st.S("outcome")))
		}
	}
	ns, err := db.All("SELECT * FROM remarks WHERE project_id=? AND (?2=0 OR step_id=?2) AND created_at>=?3 ORDER BY id", id, step, since)
	if err != nil {
		return "", err
	}
	if len(ns) > 0 {
		w("## Notes and decisions\n\n")
		for _, n := range ns {
			w("- %s UTC, %s, %s: %s\n", stampOf(n.I("created_at")), who(n.I("user_id")), n.S("kind"), mdLine(n.S("text")))
		}
	}
	return b.String(), nil
}

// zipOf packs a state. Every state can be taken away exactly as it was.
func zipOf(t source.Tree, read func(string) (string, error)) (string, error) {
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	for _, n := range t.Names() {
		d, err := read(t[n].Hash)
		if err != nil {
			return "", err
		}
		h := &zip.FileHeader{Name: n, Method: zip.Deflate}
		h.SetMode(map[bool]fs.FileMode{true: 0o755, false: 0o644}[t[n].Exec])
		f, err := z.CreateHeader(h)
		if err != nil {
			return "", err
		}
		if _, err := f.Write([]byte(d)); err != nil {
			return "", err
		}
	}
	err := z.Close()
	return b.String(), err
}

func (s *service) exportRoutes() {
	a, db := s.a, s.a.DB
	a.Member("GET /app/projects/{id}/zip", "viewer", func(c *ctx) error {
		p, err := s.project(c)
		if err != nil {
			return err
		}
		id := p.I("head")
		if n := number(c.F("state")); n > 0 {
			id = db.Int("SELECT id FROM states WHERE project_id=? AND n=?", p.I("id"), n)
		}
		if id == 0 {
			return userErr("There are no files yet.")
		}
		t, st, err := treeOf(db, p.I("id"), id)
		if err != nil {
			return err
		}
		out, err := zipOf(t, s.reader(db, p.I("id")))
		if err != nil {
			return err
		}
		return attach(c, fmt.Sprintf("%s-%d.zip", fileName(p.S("title"), "project"), st.I("n")), "application/zip", out)
	})
	read := func(c *ctx) (Row, string, error) {
		p, err := s.project(c)
		if err != nil {
			return nil, "", err
		}
		since := int64(0)
		if d := number(c.F("days")); d > 0 {
			since = s.now() - clamp(d, 1, 3650)*86400
		}
		step := number(c.F("step"))
		if step > 0 && s.parentOf("steps", step) != p.I("id") {
			return nil, "", platform.ErrNotFound
		}
		out, err := s.report(p, step, since)
		return p, out, err
	}
	a.Member("GET /app/projects/{id}/report", "viewer", func(c *ctx) error {
		p, out, err := read(c)
		if err != nil {
			return err
		}
		if c.F("as") == "md" {
			return attach(c, fileName(p.S("title"), "project")+"-report.md", "text/markdown; charset=utf-8", out)
		}
		return s.page(c, p, "report", Row{"Title": p.S("title"), "Report": out, "Days": number(c.F("days"))})
	})
}

func apiProject(p Row, h int64) Row {
	return Row{"id": p.I("id"), "title": p.S("title"), "aim": p.S("aim"), "status": p.S("status"), "state": h, "created_at": p.I("created_at")}
}

func (s *service) apiStep(p, st Row) Row {
	o := Row{"id": st.I("id"), "number": st.I("n"), "title": st.S("title"), "aim": st.S("aim"), "proof": st.S("proof"), "status": st.S("status"), "outcome": st.S("outcome"), "minutes": secondsOf(s.a.DB, st.I("id"), s.now()) / 60}
	if st.S("status") == "open" {
		m := []string{}
		for _, g := range gates(s.a.DB, p, st) {
			if !g.OK {
				m = append(m, strings.TrimSpace(g.Say+". "+g.How))
			}
		}
		o["missing"] = m
	}
	return o
}

// apiRoutes are for other programs. They can plan, propose, note and read. Accepting a place, giving a review and
// finishing a step stay with people in the browser.
func (s *service) apiRoutes() {
	a, db := s.a, s.a.DB
	stepOf := func(c *ctx) (Row, Row, error) { return s.stepAnd(c, c.ID("id")) }
	a.API("GET /api/v1/projects", "viewer", func(c *ctx) error {
		ps, err := s.seen(c, "ORDER BY p.id DESC LIMIT 200")
		if err != nil {
			return err
		}
		out := []Row{}
		for _, p := range ps {
			out = append(out, apiProject(p, s.headOf(p).N))
		}
		return c.JSON(200, Row{"data": out})
	})
	a.API("GET /api/v1/projects/{id}", "viewer", func(c *ctx) error {
		p, err := s.project(c)
		if err != nil {
			return err
		}
		ss, err := db.All("SELECT * FROM steps WHERE project_id=? ORDER BY status='planned',COALESCE(opened_at,ended_at,0),pos", p.I("id"))
		if err != nil {
			return err
		}
		o, steps := apiProject(p, s.headOf(p).N), []Row{}
		for _, st := range ss {
			steps = append(steps, s.apiStep(p, st))
		}
		o["steps"] = steps
		w, err := s.whereWereWe(db, p, c.UID())
		if err != nil {
			return err
		}
		o["next"] = w.Do
		return c.JSON(200, o)
	})
	a.API("GET /api/v1/projects/{id}/report", "viewer", func(c *ctx) error {
		p, err := s.project(c)
		if err != nil {
			return err
		}
		out, err := s.report(p, 0, 0)
		if err != nil {
			return err
		}
		return attach(c, fileName(p.S("title"), "project")+"-report.md", "text/markdown; charset=utf-8", out)
	})
	a.API("POST /api/v1/projects/{id}/steps", "editor", func(c *ctx) error {
		in := struct{ Title, Aim, Proof string }{}
		if err := (mate{ctx: c}).in(&in); err != nil {
			return err
		}
		var st, p Row
		if err := s.write(c, c.ID("id"), func(x *act) error {
			id, err := x.addStep(Plan{Title: in.Title, Aim: in.Aim, Proof: in.Proof})
			if err != nil {
				return err
			}
			p = x.p
			st, err = x.step(id)
			return err
		}); err != nil {
			return err
		}
		return c.JSON(201, s.apiStep(p, st))
	})
	a.API("GET /api/v1/steps/{id}", "viewer", func(c *ctx) error {
		p, st, err := stepOf(c)
		if err != nil {
			return err
		}
		o := s.apiStep(p, st)
		ps, err := s.patchesOf(db, st.I("id"))
		if err != nil {
			return err
		}
		out := []Row{}
		for _, v := range ps {
			out = append(out, Row{"id": v.I("id"), "title": v.S("title"), "by_model": v.B("by_model"), "waiting": v.Waiting, "accepted": v.In, "refused": v.No, "taken_back": v.Back})
		}
		o["patches"] = out
		ks, err := db.All("SELECT id,kind,name,status,code,millis,ended_at FROM checks WHERE step_id=? ORDER BY id DESC LIMIT 50", st.I("id"))
		if err != nil {
			return err
		}
		o["checks"] = ks
		return c.JSON(200, o)
	})
	a.API("POST /api/v1/steps/{id}/patches", "editor", func(c *ctx) error {
		in := struct{ Title, Why, Patch string }{}
		if err := (mate{ctx: c}).in(&in); err != nil {
			return err
		}
		id, note := int64(0), ""
		if err := s.write(c, s.parentOf("steps", c.ID("id")), func(x *act) error {
			ps, err := readPatch(in.Patch)
			if err != nil {
				return err
			}
			id, note, err = x.propose(c.ID("id"), Offer{Title: in.Title, Why: in.Why, Parts: ps})
			return err
		}); err != nil {
			return err
		}
		return c.JSON(201, Row{"id": id, "note": note, "address": fmt.Sprintf("%s/app/patches/%d", s.a.Cfg.BaseURL, id)})
	})
	a.API("GET /api/v1/patches/{id}", "viewer", func(c *ctx) error {
		p, err := projectOf(db, c, s.parentOf("patches", c.ID("id")))
		if err != nil {
			return err
		}
		q, err := db.One("SELECT * FROM patches WHERE id=?", c.ID("id"))
		if err != nil {
			return err
		}
		fs, err := s.lookAhead(db, p, q.I("id"))
		if err != nil {
			return err
		}
		out, ps := []Row{}, []Part{}
		for _, f := range fs {
			for _, l := range f.Places {
				o := Row{"place": l.Row.I("n"), "file": f.Name, "change": l.Op, "status": l.Row.S("status"), "added": l.Add, "removed": l.Del}
				if st := l.Row.S("status"); st == "waiting" || st == "undone" {
					o["fits"], o["conflict"] = l.Fits, l.Clash
				}
				out = append(out, o)
				ps = append(ps, l.Part)
			}
		}
		return c.JSON(200, Row{"id": q.I("id"), "step": q.I("step_id"), "title": q.S("title"), "why": q.S("why"), "by_model": q.B("by_model"), "places": out, "patch": patch.Format(filesOf(ps))})
	})
	a.API("POST /api/v1/projects/{id}/notes", "editor", func(c *ctx) error {
		in := struct {
			Text, Kind string
			Step       int64
		}{}
		if err := (mate{ctx: c}).in(&in); err != nil {
			return err
		}
		if in.Kind == "pause" {
			in.Kind = "note"
		}
		if err := s.write(c, c.ID("id"), func(x *act) error { return x.remark(in.Step, in.Kind, in.Text) }); err != nil {
			return err
		}
		return c.JSON(201, Row{"ok": true})
	})
	a.API("POST /api/v1/read", "viewer", func(c *ctx) error {
		in := struct{ Output string }{}
		if err := (mate{ctx: c}).in(&in); err != nil {
			return err
		}
		text, _ := source.Mask(source.Plain(clip(in.Output, mostOutput)))
		r := s.readOutput(db, c.WSID(), text)
		return c.JSON(200, Row{"summary": r.Say(), "language": r.Lang, "problems": r.Problems, "hints": r.Hints})
	})
}
