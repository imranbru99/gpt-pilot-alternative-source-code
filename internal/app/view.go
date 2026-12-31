package app

import (
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/imranbru99/gpt-pilot-alternative-source-code/internal/patch"
	"github.com/imranbru99/gpt-pilot-alternative-source-code/internal/platform"
	"github.com/imranbru99/gpt-pilot-alternative-source-code/internal/source"
	"github.com/imranbru99/gpt-pilot-alternative-source-code/internal/trace"
)

// DLine is one line of a change as a page shows it. Mid is what differs from the line it replaces.
type DLine struct {
	Op             string
	Old, New       int
	Pre, Mid, Post string
	NoEnd, CR      bool
}

func shown(l patch.Line) (string, bool, bool) {
	t, end := strings.CutSuffix(l.Text, "\n")
	t, cr := strings.CutSuffix(t, "\r")
	return source.Show(t), !end, cr
}

// drawHunk numbers the lines of a hunk and marks what changed inside of lines that belong together.
func drawHunk(h patch.Hunk) []DLine {
	out := make([]DLine, len(h.Lines))
	a, b, crs := h.OldStart, h.NewStart, 0
	for i, l := range h.Lines {
		t, no, cr := shown(l)
		out[i] = DLine{Op: l.Op, Pre: t, NoEnd: no, CR: cr}
		if cr {
			crs++
		}
		if l.Op != "+" {
			out[i].Old = a
			a++
		}
		if l.Op != "-" {
			out[i].New = b
			b++
		}
	}
	for i := range out { // only worth a word where the ends of the lines differ
		out[i].CR = out[i].CR && crs < len(out)
	}
	for i := 0; i < len(out); {
		if out[i].Op != "-" {
			i++
			continue
		}
		j := i
		for j < len(out) && out[j].Op == "-" {
			j++
		}
		k := j
		for k < len(out) && out[k].Op == "+" {
			k++
		}
		if k-j == j-i {
			for n := range j - i {
				within(&out[i+n], &out[j+n])
			}
		}
		i = k
	}
	return out
}

func within(x, y *DLine) {
	a, b := x.Pre, y.Pre
	i := 0
	for i < len(a) && i < len(b) && a[i] == b[i] {
		i++
	}
	for i > 0 && (i < len(a) && !utf8.RuneStart(a[i]) || i < len(b) && !utf8.RuneStart(b[i])) {
		i--
	}
	j := 0
	for j < len(a)-i && j < len(b)-i && a[len(a)-1-j] == b[len(b)-1-j] {
		j++
	}
	for j > 0 && !utf8.RuneStart(a[len(a)-j]) {
		j--
	}
	if 3*(i+j) < max(len(a), len(b)) { // hardly anything in common
		return
	}
	x.Pre, x.Mid, x.Post = a[:i], a[i:len(a)-j], a[len(a)-j:]
	y.Pre, y.Mid, y.Post = b[:i], b[i:len(b)-j], b[len(b)-j:]
}

// Place is one place of a patch on a page.
type Place struct {
	Part
	Row             Row
	Lines           []DLine
	Add, Del, Lower int
	Fits            bool
	Clash           string
	Now             []DLine // the lines that stand there now, when it does not fit
	Hidden          []string
}

// FileView is a file of a patch with its places.
type FileView struct {
	Name, Old, Op string
	Places        []Place
	Add, Del      int
}

func opSay(p Part) string {
	switch p.Op {
	case "new":
		if p.Exec {
			return "new file, may be run"
		}
		return "new file"
	case "delete":
		return "file is removed"
	case "rename":
		return "renamed from " + source.Show(p.Old)
	case "mode":
		if p.Exec {
			return "may be run"
		}
		return "may no longer be run"
	}
	return ""
}

// lookAhead shows the places of a patch, and for open ones whether they would fit into the files of now.
func (s *service) lookAhead(db reader, p Row, patchID int64) ([]FileView, error) {
	rs, err := db.All("SELECT * FROM parts WHERE patch_id=? ORDER BY n", patchID)
	if err != nil {
		return nil, err
	}
	t, _, err := treeOf(db, p.I("id"), p.I("head"))
	if err != nil {
		return nil, err
	}
	fresh := map[string]string{} // what earlier places of this patch would write
	b := bench{tree: t, leave: source.Patterns(p.S("leave")),
		read: func(h string) (string, error) {
			if d, ok := fresh[h]; ok {
				return d, nil
			}
			return blobOf(db, p.I("id"), h)
		},
		write: func(d string) (source.Entry, error) {
			h := source.Sum(d)
			fresh[h] = d
			return source.Entry{Hash: h, Size: int64(len(d))}, nil
		}}
	out := []FileView{}
	at := map[string]int{}
	moved := map[string]int{}
	for _, r := range rs {
		q := partOf(r)
		v := Place{Part: q, Row: r, Lines: drawHunk(q.Hunk)}
		v.Add, v.Del = q.count()
		name := q.Name()
		if st := r.S("status"); st == "accepted" && q.Op == "edit" {
			moved[name] += v.Add - v.Del
		} else if st == "waiting" || st == "undone" {
			before := b.tree[name]
			low, err := b.apply(q, moved[name])
			if c, ok := err.(clash); ok {
				v.Clash = string(c)
				if q.Op == "edit" && before.Hash != "" {
					if d, err := b.read(before.Hash); err == nil {
						v.Now = around(d, q.Hunk.OldStart+moved[name], len(q.Hunk.Old()))
					}
				}
			} else if err != nil {
				return nil, err
			} else {
				v.Fits, v.Lower = true, low
				if q.Op == "edit" {
					moved[name] += v.Add - v.Del
				}
			}
		}
		for _, l := range q.Hunk.Lines {
			if l.Op == "+" {
				if f := source.Find(l.Text); len(f) > 0 && !slices.Contains(v.Hidden, f[0].Kind) {
					v.Hidden = append(v.Hidden, f[0].Kind)
				}
			}
		}
		i, ok := at[name]
		if !ok {
			i = len(out)
			at[name] = i
			out = append(out, FileView{Name: name, Old: q.Old})
		}
		if o := opSay(q); o != "" {
			out[i].Op = strings.TrimPrefix(out[i].Op+", "+o, ", ")
		}
		out[i].Places = append(out[i].Places, v)
		out[i].Add += v.Add
		out[i].Del += v.Del
	}
	return out, nil
}

func around(text string, start, n int) []DLine {
	ls := patch.Split(text)
	a, z := max(0, start-1), min(len(ls), start-1+max(n, 3))
	out := []DLine{}
	for i := min(a, len(ls)); i < z && len(out) < 40; i++ {
		t, _, _ := shown(patch.Line{Text: ls[i]})
		out = append(out, DLine{Op: " ", New: i + 1, Pre: t})
	}
	return out
}

// PatchView is a patch in a list.
type PatchView struct {
	Row
	Files                 string
	Waiting, In, No, Back int64
	Add, Del              int
}

func (s *service) patchesOf(db reader, step int64) ([]PatchView, error) {
	rs, err := db.All("SELECT * FROM patches WHERE step_id=? ORDER BY id DESC LIMIT 100", step)
	if err != nil {
		return nil, err
	}
	out := []PatchView{}
	for _, r := range rs {
		v := PatchView{Row: r}
		ps, err := db.All("SELECT * FROM parts WHERE patch_id=? ORDER BY n", r.I("id"))
		if err != nil {
			return nil, err
		}
		names := []string{}
		for _, q := range ps {
			p := partOf(q)
			if n := source.Show(p.Name()); !slices.Contains(names, n) {
				names = append(names, n)
			}
			a, d := p.count()
			v.Add, v.Del = v.Add+a, v.Del+d
			switch q.S("status") {
			case "waiting":
				v.Waiting++
			case "accepted":
				v.In++
			case "refused":
				v.No++
			case "undone":
				v.Back++
			}
		}
		if len(names) > 3 {
			names = append(names[:3], fmt.Sprintf("and %d more", len(names)-3))
		}
		v.Files = strings.Join(names, ", ")
		out = append(out, v)
	}
	return out, nil
}

// CheckView is a check with what the rules read from its output.
type CheckView struct {
	Row
	Reading  trace.Reading
	Here     bool // it ran on exactly the present files
	Links    map[string]string
	StateSay string
	Took     string
}

func (s *service) checkView(db reader, p, k Row, names []string) CheckView {
	v := CheckView{Row: k, Reading: readingOf(k.S("reading")), Links: map[string]string{}}
	if ms := k.I("millis"); ms > 0 {
		v.Took = fmt.Sprintf("%.1f s", float64(ms)/1000)
	}
	head, _ := db.One("SELECT hash FROM states WHERE id=?", p.I("head"))
	v.Here = head != nil && k.S("hash") == head.S("hash")
	if k.S("hash") != "" && !v.Here {
		v.StateSay = "on files that never were a state of this project"
		if r, _ := db.One("SELECT n FROM states WHERE project_id=? AND hash=? ORDER BY id DESC LIMIT 1", p.I("id"), k.S("hash")); r != nil {
			v.StateSay = fmt.Sprintf("on state %d", r.I("n"))
		}
	}
	for _, q := range v.Reading.Problems {
		for _, l := range q.Places {
			if f := trace.Resolve(l.File, names); f != "" && l.Ours {
				v.Links[l.File] = f
			}
		}
	}
	return v
}

// Where answers the question everybody has after a break.
type Where struct {
	Pause   Row
	Step    Row
	Gates   []Gate
	Missing int
	Waiting int64
	Check   Row
	Trail   Row
	Guesses []Row
	Next    Row
	News    []Row
	Do      string // the next thing to do
	Href    string
	Done    int64
	All     int64
}

func (s *service) whereWereWe(db reader, p Row, uid int64) (Where, error) {
	w := Where{}
	id := p.I("id")
	var err error
	one := func(q string, args ...any) Row {
		if err != nil {
			return nil
		}
		var r Row
		r, err = db.One(q, args...)
		return r
	}
	w.Pause = one("SELECT * FROM remarks WHERE project_id=? AND kind='pause' ORDER BY id DESC LIMIT 1", id)
	w.Step = one("SELECT * FROM steps WHERE project_id=? AND status='open'", id)
	w.Next = one("SELECT * FROM steps WHERE project_id=? AND status='planned' ORDER BY pos LIMIT 1", id)
	w.Done = db.Int("SELECT COUNT(*) FROM steps WHERE project_id=? AND status='done'", id)
	w.All = db.Int("SELECT COUNT(*) FROM steps WHERE project_id=? AND status<>'dropped'", id)
	if err != nil {
		return w, err
	}
	head := projectHref(id)
	switch {
	case p.S("status") == "closed":
		w.Do = "This project is closed."
	case p.S("status") == "paused":
		w.Do = "Resume the project."
	case p.I("head") == 0:
		w.Do, w.Href = "Bring the files in: with the companion, or as a ZIP file.", head+"/files"
	case w.Step == nil && w.Next != nil:
		w.Do, w.Href = fmt.Sprintf("Open step %d, “%s”.", w.Next.I("n"), w.Next.S("title")), stepHref(w.Next.I("id"))
	case w.Step == nil:
		w.Do = "Plan the next step."
	}
	if w.Step != nil {
		sid := w.Step.I("id")
		w.Gates = gates(db, p, w.Step)
		for _, g := range w.Gates {
			if !g.OK {
				w.Missing++
			}
		}
		w.Waiting = db.Int("SELECT COUNT(*) FROM parts q JOIN patches a ON a.id=q.patch_id WHERE a.step_id=? AND q.status='waiting'", sid)
		w.Check = one("SELECT * FROM checks WHERE step_id=? ORDER BY id DESC LIMIT 1", sid)
		w.Trail = one("SELECT * FROM trails WHERE step_id=? AND status='open' ORDER BY id DESC LIMIT 1", sid)
		if w.Trail != nil && err == nil {
			w.Guesses, err = db.All("SELECT * FROM clues WHERE trail_id=? AND kind='guess' AND status='open' ORDER BY id LIMIT 5", w.Trail.I("id"))
		}
		if w.Do == "" {
			w.Href = stepHref(sid)
			switch {
			case w.Trail != nil && w.Waiting == 0 && w.Gates[1].OK:
				w.Do, w.Href = "It passes now. Write down what the cause was.", trailHref(w.Trail.I("id"))
			case w.Trail != nil && w.Waiting == 0:
				w.Do, w.Href = "Follow the trail: "+w.Trail.S("title"), trailHref(w.Trail.I("id"))
			case w.Waiting > 0:
				w.Do = "Decide about " + plural(w.Waiting, "place") + " of a patch."
			case !w.Gates[1].OK && w.Step.I("base") == p.I("head"):
				w.Do = "Propose the first patch."
			case !w.Gates[1].OK:
				w.Do = "Check the present files."
			case w.Missing > 0:
				w.Do = "Ask somebody for a review."
			default:
				w.Do = "Everything is there. Finish the step."
			}
		}
	}
	if err != nil {
		return w, err
	}
	since := db.Int("SELECT story_id FROM visits WHERE project_id=? AND user_id=?", id, uid)
	if since > 0 {
		w.News, err = db.All("SELECT * FROM story WHERE project_id=? AND id>? AND user_id<>? ORDER BY id DESC LIMIT 8", id, since, uid)
	}
	return w, err
}

// visited remembers up to where a person has read. A look within half an hour belongs to the same sitting.
func (s *service) visited(p Row, uid int64) error {
	now := s.now()
	v, err := s.a.DB.One("SELECT * FROM visits WHERE project_id=? AND user_id=?", p.I("id"), uid)
	if err != nil {
		return err
	}
	switch {
	case v == nil:
		_, err = s.a.DB.Run("INSERT OR IGNORE INTO visits(project_id,user_id,story_id,at) VALUES(?1,?2,COALESCE((SELECT MAX(id) FROM story WHERE project_id=?1),0),?3)", p.I("id"), uid, now)
	case now-v.I("at") > 1800:
		_, err = s.a.DB.Run("UPDATE visits SET at=?1,story_id=COALESCE((SELECT MAX(id) FROM story WHERE project_id=?2 AND created_at<=?3),0) WHERE project_id=?2 AND user_id=?4", now, p.I("id"), v.I("at"), uid)
	case now-v.I("at") > 60:
		_, err = s.a.DB.Run("UPDATE visits SET at=? WHERE project_id=? AND user_id=?", now, p.I("id"), uid)
	}
	return err
}

// Secs is a time that a page writes in hours and minutes.
type Secs int64

func (s Secs) String() string { return sayTime(int64(s)) }

func sayTime(sec int64) string {
	m := (sec + 30) / 60
	if m < 60 {
		return fmt.Sprintf("%d min", m)
	}
	return fmt.Sprintf("%d h %02d min", m/60, m%60)
}

// sayMicro writes a cost in millionths of a dollar.
func sayMicro(n int64) string {
	if n > 0 && n < 10000 {
		return fmt.Sprintf("$%.4f", float64(n)/1e6)
	}
	return dollars((n + 5000) / 10000)
}

func dollars(cents int64) string { return platform.Money(cents) }

// Tree is a folder of the project on a page.
type Folder struct {
	Name  string
	Files []FileRow
}

// FileRow is a file in a list.
type FileRow struct {
	Path, Name string
	Size       int64
	Exec       bool
	Released   bool
}

func foldersOf(t source.Tree, released map[string]bool, q string) []Folder {
	out := []Folder{}
	at := map[string]int{}
	q = strings.ToLower(q)
	for _, p := range t.Names() {
		if q != "" && !strings.Contains(strings.ToLower(p), q) {
			continue
		}
		d, n := "", p
		if k := strings.LastIndexByte(p, '/'); k >= 0 {
			d, n = p[:k], p[k+1:]
		}
		i, ok := at[d]
		if !ok {
			i = len(out)
			at[d] = i
			out = append(out, Folder{Name: d})
		}
		out[i].Files = append(out[i].Files, FileRow{p, n, t[p].Size, t[p].Exec, released[p]})
	}
	slices.SortStableFunc(out, func(a, b Folder) int { return strings.Compare(a.Name, b.Name) })
	return out
}
