package app

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/imranbru99/gpt-pilot-alternative-source-code/internal/change"
	"github.com/imranbru99/gpt-pilot-alternative-source-code/internal/patch"
	"github.com/imranbru99/gpt-pilot-alternative-source-code/internal/platform"
	"github.com/imranbru99/gpt-pilot-alternative-source-code/internal/source"
)

func draftOf(j Row) Draft {
	d := Draft{}
	if j.S("status") == "ready" {
		_ = json.Unmarshal([]byte(j.S("result")), &d)
	}
	return d
}

func sentOf(s string) []Sent {
	out := []Sent{}
	_ = json.Unmarshal([]byte(s), &out)
	return out
}

func (s *service) stepAnd(c *ctx, id int64) (Row, Row, error) {
	p, err := projectOf(s.a.DB, c, s.parentOf("steps", id))
	if err != nil {
		return nil, nil, err
	}
	st, err := s.a.DB.One("SELECT * FROM steps WHERE id=?", id)
	if err == nil && st == nil {
		err = platform.ErrNotFound
	}
	return p, st, err
}

// onStep changes a step and goes back to its page.
func (s *service) onStep(c *ctx, mark, say string, fn func(*act) error) error {
	if err := s.write(c, s.parentOf("steps", c.ID("id")), fn); err != nil {
		return err
	}
	return c.Go(stepHref(c.ID("id"))+mark, say)
}

func (s *service) stepRoutes() {
	a, db := s.a, s.a.DB
	a.Member("GET /app/steps/{id}", "viewer", func(c *ctx) error {
		p, st, err := s.stepAnd(c, c.ID("id"))
		if err != nil {
			return err
		}
		id := st.I("id")
		ps, err := s.patchesOf(db, id)
		if err != nil {
			return err
		}
		ks, err := db.All("SELECT k.*,d.name AS device FROM checks k LEFT JOIN companions d ON d.id=k.companion_id WHERE k.step_id=? ORDER BY k.id DESC LIMIT 30", id)
		if err != nil {
			return err
		}
		t, _, err := treeOf(db, p.I("id"), p.I("head"))
		if err != nil {
			return err
		}
		names := t.Names()
		checks := []CheckView{}
		for _, k := range ks {
			checks = append(checks, s.checkView(db, p, k, names))
		}
		trails, err := db.All("SELECT t.*,(SELECT COUNT(*) FROM clues k WHERE k.trail_id=t.id) AS clues FROM trails t WHERE step_id=? ORDER BY id DESC", id)
		if err != nil {
			return err
		}
		notes, err := db.All("SELECT * FROM remarks WHERE step_id=? ORDER BY id DESC LIMIT 100", id)
		if err != nil {
			return err
		}
		revs, err := db.All("SELECT r.*,e.n AS state_n FROM reviews r JOIN states e ON e.id=r.state_id WHERE r.step_id=? ORDER BY r.id DESC", id)
		if err != nil {
			return err
		}
		times, err := db.All("SELECT user_id,SUM(COALESCE(ended_at,?)-started_at) AS secs,MAX(ended_at IS NULL) AS runs FROM stints WHERE step_id=? GROUP BY user_id ORDER BY secs DESC", s.now(), id)
		if err != nil {
			return err
		}
		for _, t := range times {
			t["secs"] = Secs(t.I("secs"))
		}
		states, err := db.All("SELECT id,n,kind,label,created_at FROM states WHERE step_id=? ORDER BY n DESC LIMIT 60", id)
		if err != nil {
			return err
		}
		story, err := db.All("SELECT * FROM story WHERE step_id=? ORDER BY id DESC LIMIT 40", id)
		if err != nil {
			return err
		}
		ds, err := s.companionsOf(p)
		if err != nil {
			return err
		}
		jobs, err := s.openJobs(p, id, 0)
		if err != nil {
			return err
		}
		d := Row{"Title": fmt.Sprintf("Step %d", st.I("n")), "Step": st, "Patches": ps, "Checks": checks, "Trails": trails, "Notes": notes, "Reviews": revs, "Times": times, "States": states, "Story": story, "Companions": ds, "Jobs": jobs,
			"Seconds": Secs(secondsOf(db, id, s.now())), "Cost": costOf(db, p, st, s.now()), "Clock": db.Int("SELECT COUNT(*) FROM stints WHERE step_id=? AND user_id=? AND ended_at IS NULL", id, c.UID()) > 0, "Mine": workers(db, id)[c.UID()],
			"Base": db.Int("SELECT n FROM states WHERE id=?", st.I("base")), "HeadN": db.Int("SELECT n FROM states WHERE id=?", p.I("head")), "EndN": db.Int("SELECT n FROM states WHERE id=?", st.I("done_state")), "Released": db.Int("SELECT COUNT(*) FROM released WHERE project_id=?", p.I("id"))}
		if m := st.I("max_cost"); m > 0 {
			d["CostText"], d["Dear"] = hundredths(m), costOf(db, p, st, s.now()) > m
		}
		d["Late"] = st.I("max_minutes") > 0 && secondsOf(db, id, s.now()) > 60*st.I("max_minutes")
		if st.S("status") == "open" {
			gs := gates(db, p, st)
			ok := true
			for _, g := range gs {
				ok = ok && g.OK
			}
			d["Gates"], d["Ready"] = gs, ok
		}
		return s.page(c, p, "step", d)
	})
	a.Member("POST /app/steps/{id}/edit", "editor", func(c *ctx) error {
		cost, ok := amount(c.F("cost"))
		if !ok {
			return userErr("Write the cost ceiling as an amount, for example 25 or 12.50.")
		}
		return s.onStep(c, "", "Saved.", func(x *act) error {
			return x.editStep(c.ID("id"), Plan{Title: c.F("title"), Aim: c.F("aim"), Proof: c.F("proof"), Minutes: number(c.F("minutes")), Cost: cost})
		})
	})
	a.Member("POST /app/steps/{id}/move", "editor", func(c *ctx) error {
		pid := s.parentOf("steps", c.ID("id"))
		if err := s.write(c, pid, func(x *act) error { return x.moveStep(c.ID("id"), c.F("way") == "up") }); err != nil {
			return err
		}
		return c.Go(projectHref(pid)+"#plan", "")
	})
	a.Member("POST /app/steps/{id}/open", "editor", func(c *ctx) error {
		return s.onStep(c, "", "The step is open, and your clock runs.", func(x *act) error { return x.openStep(c.ID("id")) })
	})
	a.Member("POST /app/steps/{id}/finish", "editor", func(c *ctx) error {
		return s.onStep(c, "", "Finished. The way back to it stays open.", func(x *act) error { return x.finish(c.ID("id"), c.F("outcome")) })
	})
	a.Member("POST /app/steps/{id}/drop", "editor", func(c *ctx) error {
		return s.onStep(c, "", "Put away.", func(x *act) error { return x.drop(c.ID("id"), c.F("why"), c.F("back") != "") })
	})
	a.Member("POST /app/steps/{id}/clock", "editor", func(c *ctx) error {
		on := c.F("on") != ""
		return s.onStep(c, "", map[bool]string{true: "Your clock runs.", false: "Your clock is stopped."}[on], func(x *act) error {
			if _, err := x.open(c.ID("id")); err != nil {
				return err
			}
			return x.clock(c.ID("id"), on)
		})
	})
	a.Member("POST /app/steps/{id}/ask-review", "editor", func(c *ctx) error {
		return s.onStep(c, "#review", "A review is asked for.", func(x *act) error {
			st, err := x.open(c.ID("id"))
			if err != nil {
				return err
			}
			if err := x.Run("UPDATE steps SET wants_review=1 WHERE id=?", st.I("id")); err != nil {
				return err
			}
			if u := number(c.F("who")); u > 0 {
				if workers(x, st.I("id"))[u] || !inProject(x, x.p, u) {
					return userErr("Ask somebody who has not worked on this step.")
				}
				x.notify(u, "Please review step “"+short(st.S("title"))+"”", stepHref(st.I("id")))
			}
			return x.log(st.I("id"), "asked for a review", "")
		})
	})
	a.Member("POST /app/steps/{id}/review", "editor", func(c *ctx) error {
		return s.onStep(c, "#review", "Your review is stored for exactly these files.", func(x *act) error { return x.review(c.ID("id"), c.F("verdict"), c.F("text")) })
	})
	a.Member("GET /app/steps/{id}/review", "viewer", func(c *ctx) error {
		p, st, err := s.stepAnd(c, c.ID("id"))
		if err != nil {
			return err
		}
		ta, sa, err := treeOf(db, p.I("id"), st.I("base"))
		if err != nil {
			return err
		}
		to := p.I("head")
		if st.S("status") != "open" {
			to = st.I("done_state")
		}
		tb, sb, err := treeOf(db, p.I("id"), to)
		if err != nil {
			return err
		}
		cs, cut, err := change.Compare(ta, tb, s.reader(db, p.I("id")), 60)
		if err != nil {
			return err
		}
		return s.page(c, p, "compare", Row{"Title": p.S("title"), "From": sa, "To": sb, "Files": viewsOf(cs), "Cut": cut, "Step": st, "Can": st.S("status") == "open" && !workers(db, st.I("id"))[c.UID()] && p.I("head") > 0, "Href": fmt.Sprintf("%s/compare?from=%d&to=%d&as=patch", projectHref(p.I("id")), sa.I("n"), sb.I("n"))})
	})
	// checks
	a.Member("POST /app/steps/{id}/checks", "editor", func(c *ctx) error {
		d, name, _ := strings.Cut(c.F("check"), ":")
		return s.onStep(c, "#checks", "Asked. The command runs only after a yes at that computer.", func(x *act) error { return x.ask(c.ID("id"), number(d), name) })
	})
	a.Member("POST /app/steps/{id}/look", "editor", func(c *ctx) error {
		return s.onStep(c, "#checks", "Written down.", func(x *act) error {
			_, err := x.look(c.ID("id"), c.F("result") == "works", c.F("what"), clip(c.R.FormValue("output"), mostOutput))
			return err
		})
	})
	a.Member("POST /app/checks/{id}/withdraw", "editor", func(c *ctx) error {
		pid := s.parentOf("checks", c.ID("id"))
		if err := s.write(c, pid, func(x *act) error { return x.withdrawCheck(c.ID("id")) }); err != nil {
			return err
		}
		return c.Go(stepHref(db.Int("SELECT step_id FROM checks WHERE id=?", c.ID("id")))+"#checks", "Withdrawn.")
	})
	// patches
	a.Member("GET /app/steps/{id}/patch", "editor", func(c *ctx) error {
		p, st, err := s.stepAnd(c, c.ID("id"))
		if err != nil {
			return err
		}
		return s.page(c, p, "newpatch", Row{"Title": "Propose a patch", "Step": st})
	})
	a.Member("POST /app/steps/{id}/patches", "editor", func(c *ctx) error {
		step := c.ID("id")
		text := c.R.FormValue("patch")
		if b, _, err := upload(c, "file", 2<<20); err != nil {
			return err
		} else if b != nil {
			text = string(b)
		}
		title, why, path, name, how := c.F("title"), c.F("why"), c.R.FormValue("path"), c.R.FormValue("name"), c.F("how")
		id, note := int64(0), ""
		if err := s.write(c, s.parentOf("steps", step), func(x *act) error {
			var ps []Part
			var err error
			switch how {
			case "edit":
				if h := number(c.F("head")); h != x.p.I("head") {
					return userErr("The files changed while you were writing. Go back, copy your text, and open the file again. Otherwise your patch would undo what others did.")
				}
				if path == "" {
					path, name = strings.TrimSpace(name), ""
					if t, e := x.files(); e != nil {
						return e
					} else if _, ok := t[path]; ok {
						return userErr("There is a file with this name already.")
					}
				}
				ps, err = x.edited(path, text, name)
			case "remove":
				ps, err = x.removal(path)
			default:
				if strings.TrimSpace(text) == "" {
					return userErr("Paste a patch, or choose a file.")
				}
				ps, err = readPatch(text)
			}
			if err != nil {
				return err
			}
			id, note, err = x.propose(step, Offer{Title: title, Why: why, Parts: ps})
			return err
		}); err != nil {
			return err
		}
		return c.Go(fmt.Sprintf("/app/patches/%d", id), strings.TrimSpace("Proposed. Nothing in the files has changed yet. "+note))
	})
	patchAnd := func(c *ctx) (Row, Row, Row, error) {
		p, err := projectOf(db, c, s.parentOf("patches", c.ID("id")))
		if err != nil {
			return nil, nil, nil, err
		}
		q, err := db.One("SELECT * FROM patches WHERE id=?", c.ID("id"))
		if err != nil {
			return nil, nil, nil, err
		}
		st, err := db.One("SELECT * FROM steps WHERE id=?", q.I("step_id"))
		return p, q, st, err
	}
	a.Member("GET /app/patches/{id}", "viewer", func(c *ctx) error {
		p, q, st, err := patchAnd(c)
		if err != nil {
			return err
		}
		fs, err := s.lookAhead(db, p, q.I("id"))
		if err != nil {
			return err
		}
		open := 0
		for _, f := range fs {
			for _, l := range f.Places {
				if l.Row.S("status") == "waiting" {
					open++
				}
			}
		}
		return s.page(c, p, "patch", Row{"Title": source.Show(q.S("title")), "Patch": q, "Step": st, "Files": fs, "Open": open, "Decide": st.S("status") == "open" && p.S("status") == "active" && c.Can("editor"), "BaseN": db.Int("SELECT n FROM states WHERE id=?", q.I("base")), "HeadN": db.Int("SELECT n FROM states WHERE id=?", p.I("head"))})
	})
	a.Member("GET /app/patches/{id}/file", "viewer", func(c *ctx) error {
		_, q, _, err := patchAnd(c)
		if err != nil {
			return err
		}
		rs, err := db.All("SELECT * FROM parts WHERE patch_id=? ORDER BY n", q.I("id"))
		if err != nil {
			return err
		}
		ps := []Part{}
		for _, r := range rs {
			ps = append(ps, partOf(r))
		}
		return attach(c, fileName(q.S("title"), "patch")+".patch", "text/x-diff; charset=utf-8", patch.Format(filesOf(ps)))
	})
	a.Member("POST /app/patches/{id}/decide", "editor", func(c *ctx) error {
		id, way := c.ID("id"), c.F("way")
		pick := ids(c.R.Form["part"])
		if k, n, ok := strings.Cut(way, "-"); ok { // the buttons beside a place
			way, pick = k, ids([]string{n})
		}
		if len(pick) == 0 {
			return userErr("Choose at least one place.")
		}
		say := ""
		if err := s.write(c, s.parentOf("patches", id), func(x *act) error {
			if way == "refuse" {
				n, err := x.refuse(id, pick, c.F("why"))
				say = plural(int64(n), "place") + " refused."
				return err
			}
			if way != "accept" {
				return platform.ErrNotFound
			}
			o, err := x.accept(id, pick)
			say = o.Say()
			return err
		}); err != nil {
			return err
		}
		return c.Go(fmt.Sprintf("/app/patches/%d", id), say)
	})
}

func (s *service) trailRoutes() {
	a, db := s.a, s.a.DB
	a.Member("POST /app/steps/{id}/trails", "editor", func(c *ctx) error {
		var id int64
		if err := s.write(c, s.parentOf("steps", c.ID("id")), func(x *act) (err error) {
			if _, err := x.open(c.ID("id")); err != nil {
				return err
			}
			if n := x.Int("SELECT id FROM trails WHERE step_id=? AND status='open'", c.ID("id")); n > 0 {
				return userErr("A trail is open in this step already.")
			}
			id, err = x.beginTrail(c.ID("id"), c.F("title"))
			return err
		}); err != nil {
			return err
		}
		return c.Go(trailHref(id), "")
	})
	a.Member("GET /app/trails/{id}", "viewer", func(c *ctx) error {
		p, err := projectOf(db, c, s.parentOf("trails", c.ID("id")))
		if err != nil {
			return err
		}
		t, err := db.One("SELECT * FROM trails WHERE id=?", c.ID("id"))
		if err != nil {
			return err
		}
		st, err := db.One("SELECT * FROM steps WHERE id=?", t.I("step_id"))
		if err != nil {
			return err
		}
		cs, err := db.All("SELECT * FROM clues WHERE trail_id=? ORDER BY id", t.I("id"))
		if err != nil {
			return err
		}
		type suspicion struct {
			Row   Row
			Tries []Row
		}
		seen, guesses, loose, at := []Row{}, []*suspicion{}, []Row{}, map[int64]*suspicion{}
		for _, k := range cs {
			switch k.S("kind") {
			case "seen":
				seen = append(seen, k)
			case "guess":
				g := &suspicion{Row: k}
				guesses = append(guesses, g)
				at[k.I("id")] = g
			default:
				if g := at[k.I("parent")]; g != nil {
					g.Tries = append(g.Tries, k)
				} else {
					loose = append(loose, k)
				}
			}
		}
		tree, _, err := treeOf(db, p.I("id"), p.I("head"))
		if err != nil {
			return err
		}
		ks, err := db.All("SELECT * FROM checks WHERE trail_id=? ORDER BY id DESC LIMIT 10", t.I("id"))
		if err != nil {
			return err
		}
		names, checks := tree.Names(), []CheckView{}
		for _, k := range ks {
			checks = append(checks, s.checkView(db, p, k, names))
		}
		jobs, err := s.openJobs(p, t.I("step_id"), t.I("id"))
		if err != nil {
			return err
		}
		passes := t.S("status") == "open" && st.S("status") == "open" && gates(db, p, st)[1].OK
		return s.page(c, p, "trail", Row{"Title": "Debugging trail", "Trail": t, "Step": st, "Seen": seen, "Guesses": guesses, "Loose": loose, "Checks": checks, "Jobs": jobs, "Passes": passes, "Open": t.S("status") == "open" && p.S("status") == "active" && c.Can("editor")})
	})
	on := func(c *ctx, mark, say string, fn func(*act) error) error {
		if err := s.write(c, s.parentOf("trails", c.ID("id")), fn); err != nil {
			return err
		}
		return c.Go(trailHref(c.ID("id"))+mark, say)
	}
	a.Member("POST /app/trails/{id}/clues", "editor", func(c *ctx) error {
		return on(c, "", "In the trail.", func(x *act) error {
			_, err := x.clue(c.ID("id"), c.F("kind"), c.F("text"), number(c.F("parent")), 0, false)
			return err
		})
	})
	a.Member("POST /app/trails/{id}/end", "editor", func(c *ctx) error {
		return on(c, "", "The trail is closed.", func(x *act) error {
			return x.endTrail(c.ID("id"), number(c.F("guess")), c.F("cause"), c.F("repair"), c.F("way") != "left")
		})
	})
	a.Member("POST /app/clues/{id}", "editor", func(c *ctx) error {
		pid, t := s.parentOf("clues", c.ID("id")), db.Int("SELECT trail_id FROM clues WHERE id=?", c.ID("id"))
		if err := s.write(c, pid, func(x *act) error { return x.settle(c.ID("id"), c.F("status"), c.F("result")) }); err != nil {
			return err
		}
		return c.Go(trailHref(t), "Written down.")
	})
}

func (s *service) modelRoutes() {
	a, db := s.a, s.a.DB
	a.Member("GET /app/projects/{id}/model", "viewer", func(c *ctx) error {
		p, err := s.project(c)
		if err != nil {
			return err
		}
		t, _, err := treeOf(db, p.I("id"), p.I("head"))
		if err != nil {
			return err
		}
		rs, err := db.All("SELECT * FROM released WHERE project_id=? ORDER BY path", p.I("id"))
		if err != nil {
			return err
		}
		rel := map[string]bool{}
		for _, r := range rs {
			rel[r.S("path")] = true
			e, ok := t[r.S("path")]
			r["there"], r["size"] = ok, e.Size
			if ok {
				b, err := blobOf(db, p.I("id"), e.Hash)
				if err != nil {
					return err
				}
				if f := source.Find(b); len(f) > 0 {
					r["held"] = fmt.Sprintf("Held back: line %d looks like a secret (%s).", f[0].Line, f[0].Kind)
				} else if !patch.IsText(b) {
					r["held"] = "Held back: not text."
				}
			}
		}
		js, err := db.All("SELECT j.id,j.kind,j.status,j.say,j.sent,j.cost,j.tokens,j.guessed,j.user_id,j.created_at,j.patch_id,s.n AS step_n FROM jobs j LEFT JOIN steps s ON s.id=j.step_id WHERE j.project_id=? ORDER BY j.id DESC LIMIT 100", p.I("id"))
		if err != nil {
			return err
		}
		for _, j := range js {
			j["n"], j["price"] = len(sentOf(j.S("sent"))), sayMicro(j.I("cost"))
		}
		return s.page(c, p, "model", Row{"Title": p.S("title"), "Spent": sayMicro(p.I("spent")), "Released": rs, "Folders": foldersOf(t, rel, ""), "Jobs": js})
	})
	a.Member("POST /app/projects/{id}/release", "editor", func(c *ctx) error {
		_ = c.F("x")
		pick := c.R.Form["file"]
		n := 0
		if err := s.write(c, c.ID("id"), func(x *act) error {
			t, err := x.files()
			if err != nil {
				return err
			}
			old, err := x.All("SELECT path FROM released WHERE project_id=?", x.pid())
			if err != nil {
				return err
			}
			was := map[string]bool{}
			for _, r := range old {
				was[r.S("path")] = true
			}
			if err := x.Run("DELETE FROM released WHERE project_id=?", x.pid()); err != nil {
				return err
			}
			added := []string{}
			for _, f := range pick {
				if _, ok := t[f]; !ok {
					continue
				}
				if err := x.Run("INSERT OR IGNORE INTO released(project_id,path,user_id,created_at) VALUES(?,?,?,?)", x.pid(), f, x.uid, s.now()); err != nil {
					return err
				}
				if n++; !was[f] {
					added = append(added, f)
				}
			}
			return x.log(0, "changed what the model may see", fmt.Sprintf("%s released. New: %s", plural(int64(n), "file"), strings.Join(added, ", ")))
		}); err != nil {
			return err
		}
		return c.Go(modelHref(c.ID("id")), plural(int64(n), "file")+" released. Everything else stays here.")
	})
	a.Member("POST /app/projects/{id}/ask", "editor", func(c *ctx) error {
		step, trail := number(c.F("step")), number(c.F("trail"))
		if !s.model(c.WSID()).Ready() {
			return userErr("No language model is connected. Everything else works without one.")
		}
		if err := s.write(c, c.ID("id"), func(x *act) error { return x.queue(c.F("kind"), step, trail, c.F("wish")) }); err != nil {
			return err
		}
		to := projectHref(c.ID("id"))
		if step > 0 {
			to = stepHref(step)
		}
		if trail > 0 {
			to = trailHref(trail)
		}
		return c.Go(to, "The request is on its way.")
	})
	a.Member("GET /app/requests/{id}", "viewer", func(c *ctx) error {
		p, err := projectOf(db, c, s.parentOf("jobs", c.ID("id")))
		if err != nil {
			return err
		}
		j, err := db.One("SELECT * FROM jobs WHERE id=?", c.ID("id"))
		if err != nil {
			return err
		}
		doc := j.S("doc")
		v := any(nil)
		if json.Unmarshal([]byte(doc), &v) == nil {
			b, _ := json.MarshalIndent(v, "", "  ")
			doc = string(b)
		}
		return s.page(c, p, "request", Row{"Title": "What was sent", "Job": j, "Sent": sentOf(j.S("sent")), "Held": sentOf(j.S("held")), "Doc": source.ShowText(doc)})
	})
	a.Member("POST /app/requests/{id}/use", "editor", func(c *ctx) error {
		id := c.ID("id")
		j, err := db.One("SELECT * FROM jobs WHERE id=?", id)
		if err != nil {
			return err
		}
		if j == nil {
			return platform.ErrNotFound
		}
		n := 0
		way := c.F("way")
		pick := ids(c.R.Form["pick"])
		if err := s.write(c, j.I("project_id"), func(x *act) (err error) {
			if way == "away" {
				return x.Run("UPDATE jobs SET status='done',say='Put away by a person.' WHERE id=? AND status='ready'", id)
			}
			if len(pick) == 0 {
				return userErr("Choose at least one proposal.")
			}
			n, err = x.useDraft(id, pick)
			return err
		}); err != nil {
			return err
		}
		to := projectHref(j.I("project_id")) + "#plan"
		if t := j.I("trail_id"); t > 0 {
			to = trailHref(t)
		}
		return c.Go(to, plural(int64(n), "proposal")+" taken over.")
	})
}
