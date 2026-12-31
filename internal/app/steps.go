package app

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/imranbru99/gpt-pilot-alternative-source-code/internal/patch"
	"github.com/imranbru99/gpt-pilot-alternative-source-code/internal/platform"
	"github.com/imranbru99/gpt-pilot-alternative-source-code/internal/source"
)

// Plan is a step as it is written down before the work.
type Plan struct {
	Title, Aim, Proof string
	Minutes, Cost     int64
	Model             bool
}

const mostSteps = 300

func (x *act) addStep(p Plan) (int64, error) {
	p.Title, p.Aim, p.Proof = line(p.Title, 160), clean(p.Aim, 4000), clean(p.Proof, 2000)
	if p.Title == "" {
		return 0, userErr("Say in a few words what this step changes.")
	}
	if x.Int("SELECT COUNT(*) FROM steps WHERE project_id=?", x.pid()) >= mostSteps {
		return 0, userErr(fmt.Sprintf("A project holds up to %d steps.", mostSteps))
	}
	by := x.uid
	id, err := x.Insert("steps", Row{"project_id": x.pid(), "n": 1 + x.Int("SELECT MAX(n) FROM steps WHERE project_id=?", x.pid()), "pos": 1 + x.Int("SELECT MAX(pos) FROM steps WHERE project_id=?", x.pid()), "user_id": by, "title": p.Title, "aim": p.Aim, "proof": p.Proof, "by_model": p.Model, "max_minutes": clamp(p.Minutes, 0, 60000), "max_cost": clamp(p.Cost, 0, 100000000), "created_at": x.s.now()})
	if err != nil {
		return 0, err
	}
	return id, x.log(id, "planned a step", p.Title)
}

func (x *act) step(id int64) (Row, error) {
	r, err := x.One("SELECT * FROM steps WHERE id=? AND project_id=?", id, x.pid())
	if err == nil && r == nil {
		err = platform.ErrNotFound
	}
	return r, err
}

func (x *act) editStep(id int64, p Plan) error {
	r, err := x.step(id)
	if err != nil {
		return err
	}
	if st := r.S("status"); st != "planned" && st != "open" {
		return userErr("This step has ended. What was written down stays as it was.")
	}
	p.Title = line(p.Title, 160)
	if p.Title == "" {
		return userErr("Say in a few words what this step changes.")
	}
	if err := x.Run("UPDATE steps SET title=?,aim=?,proof=?,max_minutes=?,max_cost=?,warned=0 WHERE id=?", p.Title, clean(p.Aim, 4000), clean(p.Proof, 2000), clamp(p.Minutes, 0, 60000), clamp(p.Cost, 0, 100000000), id); err != nil {
		return err
	}
	if r.S("status") == "open" {
		return x.log(id, "changed the words of the step", "")
	}
	return nil
}

func (x *act) moveStep(id int64, up bool) error {
	r, err := x.step(id)
	if err != nil {
		return err
	}
	q := "SELECT * FROM steps WHERE project_id=? AND status='planned' AND pos>? ORDER BY pos LIMIT 1"
	if up {
		q = "SELECT * FROM steps WHERE project_id=? AND status='planned' AND pos<? ORDER BY pos DESC LIMIT 1"
	}
	o, err := x.One(q, x.pid(), r.I("pos"))
	if err != nil || o == nil || r.S("status") != "planned" {
		return err
	}
	if err := x.Run("UPDATE steps SET pos=? WHERE id=?", o.I("pos"), id); err != nil {
		return err
	}
	return x.Run("UPDATE steps SET pos=? WHERE id=?", r.I("pos"), o.I("id"))
}

func (x *act) openStep(id int64) error {
	r, err := x.step(id)
	if err != nil {
		return err
	}
	if o, err := x.One("SELECT n,title FROM steps WHERE project_id=? AND status='open'", x.pid()); err != nil {
		return err
	} else if o != nil {
		return userErr(fmt.Sprintf("Step %d “%s” is still open. One step at a time: finish it, or put it away.", o.I("n"), short(o.S("title"))))
	}
	what, base := "opened the step", x.p.I("head")
	switch r.S("status") {
	case "done", "dropped":
		what = "opened the step again"
	}
	if err := x.Run("UPDATE steps SET status='open',base=?,opened_at=COALESCE(opened_at,?),ended_at=NULL,done_state=0 WHERE id=?", base, x.s.now(), id); err != nil {
		return err
	}
	if err := x.log(id, what, r.S("title")); err != nil {
		return err
	}
	return x.clock(id, true)
}

// clock starts or stops the time of the person in a step. A person has one running clock at most.
func (x *act) clock(step int64, on bool) error {
	now := x.s.now()
	if err := x.Run("UPDATE stints SET ended_at=?1 WHERE user_id=?2 AND ended_at IS NULL", now, x.uid); err != nil || !on || x.uid == 0 {
		return err
	}
	_, err := x.Insert("stints", Row{"project_id": x.pid(), "step_id": step, "user_id": x.uid, "started_at": now, "seen_at": now})
	return err
}

func (x *act) open(id int64) (Row, error) {
	r, err := x.step(id)
	if err != nil {
		return nil, err
	}
	if r.S("status") != "open" {
		return nil, userErr("This step is not open.")
	}
	return r, nil
}

// secondsOf is the time all people spent on a step.
func secondsOf(db reader, step, now int64) int64 {
	return db.Int("SELECT SUM(COALESCE(ended_at,?)-started_at) FROM stints WHERE step_id=?", now, step)
}

// costOf is what a step cost so far, in cents: time at the hourly rate of the project, and requests to the model.
func costOf(db reader, p, step Row, now int64) int64 {
	return secondsOf(db, step.I("id"), now)*p.I("rate")/3600 + (step.I("spent")+9999)/10000
}

// Gate is one condition for finishing a step.
type Gate struct {
	OK       bool
	Say, How string
}

// gates lists what is needed before a step counts as done. All of it is about the files as they are now: a check or a
// review of an earlier state does not count.
func gates(db reader, p, step Row) []Gate {
	id := step.I("id")
	hash := ""
	if r, _ := db.One("SELECT hash FROM states WHERE id=?", p.I("head")); r != nil {
		hash = r.S("hash")
	}
	out := []Gate{}
	n := db.Int("SELECT COUNT(*) FROM parts q JOIN patches a ON a.id=q.patch_id WHERE a.step_id=? AND q.status='waiting'", id)
	g := Gate{n == 0, "Every proposed place is decided", ""}
	if n > 0 {
		g.How = plural(n, "place") + " waiting for a yes or a no."
	}
	out = append(out, g)
	q := "SELECT * FROM checks WHERE step_id=? AND hash=? AND status IN ('passed','failed')"
	g = Gate{Say: "A check passed on exactly these files"}
	if p.B("need_run") {
		q += " AND kind='run'"
		g.Say = "A command passed on exactly these files"
	}
	if k, _ := db.One(q+" ORDER BY id DESC LIMIT 1", id, hash); k == nil {
		g.How = "No check of the present files yet."
		if db.Int("SELECT COUNT(*) FROM checks WHERE step_id=? AND status='passed'", id) > 0 {
			g.How = "The files changed after the last check that passed."
		}
	} else if k.S("status") == "failed" {
		g.How = "The last check of these files failed."
	} else {
		g.OK, g.How = true, "“"+short(k.S("name"))+"”"
	}
	out = append(out, g)
	if n := db.Int("SELECT COUNT(*) FROM trails WHERE step_id=? AND status='open'", id); n > 0 {
		out = append(out, Gate{false, "No debugging trail is open", "Write down cause and repair, or close the trail without a result."})
	}
	if p.B("need_review") || step.B("wants_review") {
		g = Gate{Say: "A second person has looked at it"}
		if r, _ := db.One("SELECT * FROM reviews WHERE step_id=? ORDER BY id DESC LIMIT 1", id); r == nil {
			g.How = "Nobody has reviewed this step yet."
		} else if r.S("verdict") != "good" {
			g.How = "The review asks for changes."
		} else if r.S("hash") != hash {
			g.How = "The files changed after the review."
		} else {
			g.OK = true
		}
		out = append(out, g)
	}
	return out
}

func (x *act) finish(id int64, outcome string) error {
	r, err := x.open(id)
	if err != nil {
		return err
	}
	for _, g := range gates(x, x.p, r) {
		if !g.OK {
			return userErr("Not yet: “" + g.Say + "” is missing. " + g.How)
		}
	}
	if err := x.Run("UPDATE steps SET status='done',done_state=?,outcome=?,ended_at=? WHERE id=?", x.p.I("head"), clean(outcome, 2000), x.s.now(), id); err != nil {
		return err
	}
	return x.leave(id, "finished the step", outcome)
}

// leave ends the clocks, requests and checks of a step that is over.
func (x *act) leave(id int64, what, text string) error {
	now := x.s.now()
	if err := x.Run("UPDATE stints SET ended_at=? WHERE step_id=? AND ended_at IS NULL", now, id); err != nil {
		return err
	}
	if err := x.Run("UPDATE checks SET status='withdrawn',say='The step ended before anybody took this check.',ended_at=? WHERE step_id=? AND status='waiting'", now, id); err != nil {
		return err
	}
	if err := x.Run("UPDATE jobs SET status='withdrawn',say='The step ended before this request was sent.',ended_at=? WHERE step_id=? AND status='waiting'", now, id); err != nil {
		return err
	}
	return x.log(id, what, text)
}

// drop puts a step away. With back, the files return to what they were before it.
func (x *act) drop(id int64, why string, back bool) error {
	r, err := x.step(id)
	if err != nil {
		return err
	}
	if st := r.S("status"); st != "open" && st != "planned" {
		return userErr("This step has ended already.")
	}
	why = clean(why, 2000)
	if r.S("status") == "open" && why == "" {
		return userErr("Say in one sentence why the step is put away. In a month nobody will know.")
	}
	if back && r.S("status") == "open" && r.I("base") > 0 && r.I("base") != x.p.I("head") {
		if _, err := x.restore(r.I("base")); err != nil && !asUser(err) {
			return err
		}
	}
	if err := x.Run("UPDATE parts SET status='refused',say='The step was put away.',user_id=?,decided_at=? WHERE status='waiting' AND patch_id IN (SELECT id FROM patches WHERE step_id=?)", x.uid, x.s.now(), id); err != nil {
		return err
	}
	if err := x.Run("UPDATE trails SET status='left',ended_at=? WHERE step_id=? AND status='open'", x.s.now(), id); err != nil {
		return err
	}
	if err := x.Run("UPDATE steps SET status='dropped',outcome=?,ended_at=? WHERE id=?", why, x.s.now(), id); err != nil {
		return err
	}
	return x.leave(id, "put the step away", why)
}

// Offer is a patch that somebody proposes.
type Offer struct {
	Title, Why string
	Parts      []Part
	Model      bool
}

// printOf is the same for patches that change the same lines in the same way.
func printOf(ps []Part) string {
	var b strings.Builder
	for _, p := range ps {
		fmt.Fprintf(&b, "%s %q %q %v %s", p.Op, p.Old, p.New, p.Exec, p.Whole)
		for _, l := range p.Hunk.Lines {
			if l.Op != " " {
				fmt.Fprintf(&b, "%s%q", l.Op, l.Text)
			}
		}
	}
	return source.Sum(b.String())
}

const mostParts = 600

// propose stores a patch for an open step. Nothing in the files changes by it.
func (x *act) propose(step int64, o Offer) (int64, string, error) {
	r, err := x.open(step)
	if err != nil {
		return 0, "", err
	}
	if o.Title = line(o.Title, 160); o.Title == "" {
		o.Title = "Changes for “" + short(r.S("title")) + "”"
	}
	if len(o.Parts) == 0 {
		return 0, "", userErr("This patch changes nothing.")
	}
	if len(o.Parts) > mostParts {
		return 0, "", userErr(fmt.Sprintf("This patch has more than %d places. Split it.", mostParts))
	}
	leave, lines := source.Patterns(x.p.S("leave")), int64(0)
	for _, p := range o.Parts {
		a, d := p.count()
		lines += int64(a + d)
		for _, n := range []string{p.Old, p.New} {
			if n == "" {
				continue
			}
			if err := source.CheckPath(n); err != nil {
				return 0, "", userErr("This patch is not taken: " + err.Error() + ".")
			}
			if source.Left(n, leave) {
				return 0, "", userErr("This patch is not taken: “" + n + "” is on the list of files that stay away from this project.")
			}
		}
	}
	if most := x.p.I("most_lines"); most > 0 && lines > most {
		return 0, "", userErr(fmt.Sprintf("This patch changes %d lines. In this project a patch has up to %d, so that somebody can really read it. Split the step, or let the lead raise the limit.", lines, most))
	}
	print := printOf(o.Parts)
	same, err := x.One("SELECT a.id,a.title,s.n,(SELECT COUNT(*) FROM parts q WHERE q.patch_id=a.id AND q.status='waiting') AS open FROM patches a JOIN steps s ON s.id=a.step_id WHERE a.project_id=? AND a.print=? ORDER BY a.id DESC LIMIT 1", x.pid(), print)
	if err != nil {
		return 0, "", err
	}
	note := ""
	if same != nil {
		if same.I("open") > 0 {
			return 0, "", userErr("Exactly this patch is waiting already: “" + short(same.S("title")) + "”.")
		}
		note = fmt.Sprintf("The same change was proposed before, in step %d as “%s”. Look there before you try it again.", same.I("n"), short(same.S("title")))
	}
	id, err := x.Insert("patches", Row{"project_id": x.pid(), "step_id": step, "user_id": x.uid, "by_model": o.Model, "title": o.Title, "why": clean(o.Why, 4000), "print": print, "base": x.p.I("head"), "created_at": x.s.now()})
	if err != nil {
		return 0, "", err
	}
	for i, p := range o.Parts {
		b, err := json.Marshal(p)
		if err != nil {
			return 0, "", err
		}
		if _, err := x.Insert("parts", Row{"project_id": x.pid(), "patch_id": id, "n": i + 1, "op": p.Op, "old": p.Old, "new": p.New, "body": string(b)}); err != nil {
			return 0, "", err
		}
	}
	what := "proposed a patch"
	if o.Model {
		what = "received a patch by the model"
	}
	return id, note, x.log(step, what, fmt.Sprintf("%s: %s", o.Title, plural(int64(len(o.Parts)), "place")))
}

func (x *act) bench() (bench, error) {
	t, err := x.files()
	return bench{tree: maps.Clone(t), leave: source.Patterns(x.p.S("leave")), read: x.s.reader(x, x.pid()), write: x.keep}, err
}

// movedBefore counts the lines that accepted places of the same patch added above this one.
func movedBefore(ps []Row, r Row) int {
	n := 0
	for _, o := range ps {
		if o.S("op") == "edit" && r.S("op") == "edit" && o.S("status") == "accepted" && o.S("new") == r.S("new") && o.I("n") < r.I("n") {
			a, d := partOf(o).count()
			n += a - d
		}
	}
	return n
}

// Outcome is what became of the places somebody accepted.
type Outcome struct {
	In, Late int
	Clashes  []string
	State    int64
}

// Say tells it in a sentence.
func (o Outcome) Say() string {
	s := plural(int64(o.In), "place") + " accepted."
	if o.In == 0 {
		s = "Nothing was accepted."
	}
	if o.Late > 0 {
		s += " " + plural(int64(o.Late), "place") + " had been decided by somebody else in the meantime."
	}
	if len(o.Clashes) > 0 {
		s += " " + plural(int64(len(o.Clashes)), "place") + " left out: " + strings.Join(o.Clashes, "; ") + "."
	}
	return s
}

// accept puts the chosen places into the files. Those that do not fit any more stay out, with the reason.
func (x *act) accept(patchID int64, ids []int64) (Outcome, error) {
	o := Outcome{}
	a, err := x.One("SELECT * FROM patches WHERE id=? AND project_id=?", patchID, x.pid())
	if err != nil {
		return o, err
	}
	if a == nil {
		return o, platform.ErrNotFound
	}
	if _, err := x.open(a.I("step_id")); err != nil {
		return o, err
	}
	ps, err := x.All("SELECT * FROM parts WHERE patch_id=? ORDER BY n", patchID)
	if err != nil {
		return o, err
	}
	b, err := x.bench()
	if err != nil {
		return o, err
	}
	in := []Row{}
	for _, r := range ps {
		if !slices.Contains(ids, r.I("id")) {
			continue
		}
		if st := r.S("status"); st != "waiting" && st != "undone" {
			o.Late++
			continue
		}
		p := partOf(r)
		before := maps.Clone(b.tree)
		if _, err := b.apply(p, movedBefore(ps, r)); err != nil {
			c, ok := err.(clash)
			if !ok {
				return o, err
			}
			b.tree = before
			if len(o.Clashes) < 5 {
				o.Clashes = append(o.Clashes, fmt.Sprintf("%s, place %d: %s", p.Name(), r.I("n"), c))
			}
			continue
		}
		r["status"] = "accepted"
		in = append(in, r)
	}
	if o.In = len(in); o.In == 0 {
		return o, userErr(o.Say())
	}
	state, _, err := x.setState(b.tree, "patch", fmt.Sprintf("%s of “%s”", plural(int64(o.In), "place"), short(a.S("title"))), x.p.I("head"), a.I("step_id"))
	if err != nil {
		return o, err
	}
	o.State = state
	for _, r := range in {
		if err := x.Run("UPDATE parts SET status='accepted',state_id=?,user_id=?,say='',decided_at=? WHERE id=?", state, x.uid, x.s.now(), r.I("id")); err != nil {
			return o, err
		}
	}
	x.notify(a.I("user_id"), "Your patch “"+short(a.S("title"))+"” was accepted, "+plural(int64(o.In), "place"), fmt.Sprintf("/app/patches/%d", patchID))
	return o, x.log(a.I("step_id"), "accepted", fmt.Sprintf("%s of “%s”", plural(int64(o.In), "place"), a.S("title")))
}

func (x *act) refuse(patchID int64, ids []int64, why string) (int, error) {
	a, err := x.One("SELECT * FROM patches WHERE id=? AND project_id=?", patchID, x.pid())
	if err != nil {
		return 0, err
	}
	if a == nil {
		return 0, platform.ErrNotFound
	}
	if _, err := x.open(a.I("step_id")); err != nil {
		return 0, err
	}
	n := 0
	for _, id := range ids {
		k, err := x.Changed("UPDATE parts SET status='refused',user_id=?,say=?,decided_at=? WHERE id=? AND patch_id=? AND status IN ('waiting','undone')", x.uid, clean(why, 1000), x.s.now(), id, patchID)
		if err != nil {
			return 0, err
		}
		n += int(k)
	}
	if n == 0 {
		return 0, userErr("Nothing was refused. Somebody else had decided about these places already.")
	}
	x.notify(a.I("user_id"), "Your patch “"+short(a.S("title"))+"”: "+plural(int64(n), "place")+" refused", fmt.Sprintf("/app/patches/%d", patchID))
	return n, x.log(a.I("step_id"), "refused", strings.TrimSpace(fmt.Sprintf("%s of “%s”. %s", plural(int64(n), "place"), a.S("title"), why)))
}

// edited turns the text of a form into a patch. Browsers send line ends in their own way, so the file decides.
func (x *act) edited(path, text, newName string) ([]Part, error) {
	t, err := x.files()
	if err != nil {
		return nil, err
	}
	text = strings.ReplaceAll(text, "\r\n", "\n")
	e, ok := t[path]
	if !ok {
		if path = strings.TrimSpace(path); path == "" {
			return nil, userErr("Give the file a name.")
		}
		p := Part{Op: "new", New: path}
		if hs := patch.Diff("", text); len(hs) > 0 {
			p.Hunk = hs[0]
		}
		return []Part{p}, nil
	}
	old, err := blobOf(x, x.pid(), e.Hash)
	if err != nil {
		return nil, err
	}
	if !patch.IsText(old) {
		return nil, userErr("This file is not text and cannot be edited here.")
	}
	n, crlf := strings.Count(old, "\n"), strings.Count(old, "\r\n")
	if crlf > 0 && crlf < n || strings.Count(old, "\r") != crlf {
		return nil, userErr("This file mixes two kinds of line ends. A page cannot keep them apart. Send a patch instead.")
	}
	if crlf > 0 {
		text = strings.ReplaceAll(text, "\n", "\r\n")
	}
	out := []Part{}
	if newName = strings.TrimSpace(newName); newName == "" {
		newName = path
	} else if newName != path {
		out = append(out, Part{Op: "rename", Old: path, New: newName})
	}
	for _, h := range patch.Diff(old, text) {
		out = append(out, Part{Op: "edit", Old: path, New: newName, Hunk: h})
	}
	return out, nil
}

// remove proposes to take a file away.
func (x *act) removal(path string) ([]Part, error) {
	t, err := x.files()
	if err != nil {
		return nil, err
	}
	e, ok := t[path]
	if !ok {
		return nil, errGone
	}
	old, err := blobOf(x, x.pid(), e.Hash)
	if err != nil {
		return nil, err
	}
	p := Part{Op: "delete", Old: path}
	if !patch.IsText(old) {
		p.Whole = e.Hash
	} else if hs := patch.Diff(old, ""); len(hs) > 0 {
		p.Hunk = hs[0]
	}
	return []Part{p}, nil
}

// remark keeps a note or a decision.
func (x *act) remark(step int64, kind, text string) error {
	if text = clean(text, 4000); text == "" {
		return userErr("Write something first.")
	}
	if kind != "decision" && kind != "pause" {
		kind = "note"
	}
	if step > 0 {
		if _, err := x.step(step); err != nil {
			return err
		}
	}
	if x.Int("SELECT COUNT(*) FROM remarks WHERE project_id=?", x.pid()) >= 5000 {
		return userErr("This project has 5,000 notes. That is enough.")
	}
	if _, err := x.Insert("remarks", Row{"project_id": x.pid(), "step_id": step, "user_id": x.uid, "kind": kind, "text": text, "created_at": x.s.now()}); err != nil {
		return err
	}
	return x.log(step, map[string]string{"note": "wrote a note", "decision": "noted a decision", "pause": "paused the project"}[kind], text)
}

// workers are the people whose work is in a step: whoever proposed or accepted a place of it.
func workers(db reader, step int64) map[int64]bool {
	rs, _ := db.All("SELECT user_id FROM patches WHERE step_id=?1 AND by_model=0 UNION SELECT q.user_id FROM parts q JOIN patches a ON a.id=q.patch_id WHERE a.step_id=?1 AND q.status='accepted' UNION SELECT user_id FROM states WHERE step_id=?1 AND kind IN ('companion','upload')", step)
	m := map[int64]bool{}
	for _, r := range rs {
		m[r.I("user_id")] = true
	}
	return m
}

func (x *act) review(id int64, verdict, text string) error {
	r, err := x.open(id)
	if err != nil {
		return err
	}
	text = clean(text, 4000)
	switch {
	case x.p.I("head") == 0:
		return userErr("There are no files to review yet.")
	case workers(x, id)[x.uid]:
		return userErr("You proposed or accepted something in this step. The review is for somebody else.")
	case verdict != "good" && verdict != "changes":
		return userErr("Say whether it is good, or what should change.")
	case verdict == "changes" && text == "":
		return userErr("Write what should change.")
	}
	_, st, err := treeOf(x, x.pid(), x.p.I("head"))
	if err != nil {
		return err
	}
	if _, err := x.Insert("reviews", Row{"project_id": x.pid(), "step_id": id, "user_id": x.uid, "state_id": x.p.I("head"), "hash": st.S("hash"), "verdict": verdict, "text": text, "created_at": x.s.now()}); err != nil {
		return err
	}
	say := map[string]string{"good": "reviewed the step: good", "changes": "reviewed the step: asks for changes"}[verdict]
	for u := range workers(x, id) {
		x.notify(u, "Step “"+short(r.S("title"))+"” was reviewed", stepHref(id))
	}
	return x.log(id, say, text)
}

func ids(vs []string) []int64 {
	out := []int64{}
	for _, v := range vs {
		if n, err := strconv.ParseInt(v, 10, 64); err == nil {
			out = append(out, n)
		}
	}
	return out
}
