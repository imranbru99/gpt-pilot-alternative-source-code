package app

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/imranbru99/gpt-pilot-alternative-source-code/internal/patch"
	"github.com/imranbru99/gpt-pilot-alternative-source-code/internal/platform"
	"github.com/imranbru99/gpt-pilot-alternative-source-code/internal/source"
)

// Part is one place of a patch that can be accepted or refused by itself.
type Part struct {
	ID    int64      `json:"-"`
	Op    string     `json:"-"` // edit, new, delete, rename, mode
	Old   string     `json:"-"`
	New   string     `json:"-"`
	Hunk  patch.Hunk `json:"h"`
	Exec  bool       `json:"x,omitempty"`
	Whole string     `json:"w,omitempty"` // for removing a file that is not text: its checksum
}

// Name is the file a part is about.
func (p Part) Name() string {
	if p.New != "" {
		return p.New
	}
	return p.Old
}

func (p Part) count() (int, int) { return p.Hunk.Count() }

func partOf(r Row) Part {
	p := Part{}
	_ = json.Unmarshal([]byte(r.S("body")), &p)
	p.ID, p.Op, p.Old, p.New = r.I("id"), r.S("op"), r.S("old"), r.S("new")
	return p
}

// clash says why a part does not go into the files as they are now.
type clash string

func (c clash) Error() string { return string(c) }

// bench applies parts to a set of files. Pages use it to look ahead, changes use it for real.
type bench struct {
	tree  source.Tree
	leave []string
	read  func(hash string) (string, error)
	write func(data string) (source.Entry, error)
}

// apply puts one part in. lower is the number of lines by which it went in lower or higher than written.
func (b bench) apply(p Part, moved int) (lower int, err error) {
	no := func(f string, a ...any) (int, error) { return 0, clash(fmt.Sprintf(f, a...)) }
	name := p.Name()
	e, here := b.tree[name]
	if p.Op == "edit" && !here && p.Old != name {
		if e, here = b.tree[p.Old]; here {
			name = p.Old // the new name has not been accepted
		}
	}
	switch p.Op {
	case "new", "rename":
		if err := source.CheckPath(p.New); err != nil {
			return no("%s", err)
		}
		if source.Left(p.New, b.leave) {
			return no("“%s” is on the list of files that stay away from this project", p.New)
		}
	case "edit", "delete", "mode":
		if !here {
			return no("the file is not there any more")
		}
	}
	put := func(name, data string, exec bool) error {
		if len(data) > source.MostFile {
			return clash("the file would become larger than 2 MB")
		}
		n, err := b.write(data)
		n.Exec = exec
		b.tree[name] = n
		return err
	}
	names := func(add, drop string) error {
		ns := []string{add}
		for n := range b.tree {
			if n != drop {
				ns = append(ns, n)
			}
		}
		if err := source.CheckNames(ns); err != nil {
			return clash(err.Error())
		}
		return nil
	}
	switch p.Op {
	case "new":
		data := strings.Join(p.Hunk.New(), "")
		if here {
			if e.Hash == source.Sum(data) {
				return no("the file is there already, with the same content")
			}
			return no("a file with this name is there by now")
		}
		if err := names(p.New, ""); err != nil {
			return 0, err
		}
		return 0, put(p.New, data, p.Exec)
	case "rename":
		if o, ok := b.tree[p.Old]; !ok {
			return no("“%s” is not there any more", p.Old)
		} else if here {
			return no("a file with the new name is there by now")
		} else if err := names(p.New, p.Old); err != nil {
			return 0, err
		} else {
			delete(b.tree, p.Old)
			b.tree[p.New] = o
		}
		return 0, nil
	case "mode":
		if e.Exec == p.Exec {
			return no("the change is in the file already")
		}
		e.Exec = p.Exec
		b.tree[name] = e
		return 0, nil
	case "delete":
		if want := p.Whole; want != "" && want != e.Hash || want == "" && e.Hash != source.Sum(strings.Join(p.Hunk.Old(), "")) {
			return no("the file has changed since. It would remove lines nobody looked at")
		}
		delete(b.tree, name)
		return 0, nil
	case "edit":
		text, err := b.read(e.Hash)
		if err != nil {
			return 0, err
		}
		if !patch.IsText(text) {
			return no("the file is not text any more")
		}
		out, at, shifted, err := patch.Put(text, patch.Adapt(text, p.Hunk), moved)
		if err != nil {
			return no("%s", err)
		}
		if shifted {
			lower = at - (p.Hunk.OldStart + moved)
		}
		return lower, put(name, out, e.Exec)
	}
	return no("this kind of change is not known")
}

// partsOf turns a unified patch into parts.
func partsOf(fs []patch.File) ([]Part, error) {
	out := []Part{}
	for _, f := range fs {
		for _, n := range []string{f.Old, f.New} {
			if n != "" {
				if err := source.CheckPath(n); err != nil {
					return nil, userErr("This patch is not taken: " + err.Error() + ".")
				}
			}
		}
		switch {
		case f.Old == "":
			p := Part{Op: "new", New: f.New, Exec: f.Mode == "+x"}
			if len(f.Hunks) > 1 || len(f.Hunks) == 1 && len(f.Hunks[0].Old()) > 0 {
				return nil, userErr("This patch is not taken: a new file has lines that should exist already.")
			}
			if len(f.Hunks) == 1 {
				p.Hunk = f.Hunks[0]
			}
			out = append(out, p)
		case f.New == "":
			p := Part{Op: "delete", Old: f.Old}
			if len(f.Hunks) > 1 || len(f.Hunks) == 1 && len(f.Hunks[0].New()) > 0 {
				return nil, userErr("This patch is not taken: a removed file keeps some lines.")
			}
			if len(f.Hunks) == 1 {
				p.Hunk = f.Hunks[0]
			}
			out = append(out, p)
		default:
			if f.Old != f.New {
				out = append(out, Part{Op: "rename", Old: f.Old, New: f.New})
			}
			if f.Mode != "" {
				out = append(out, Part{Op: "mode", Old: f.Old, New: f.New, Exec: f.Mode == "+x"})
			}
			for _, h := range f.Hunks {
				out = append(out, Part{Op: "edit", Old: f.Old, New: f.New, Hunk: h})
			}
		}
	}
	return out, nil
}

// filesOf is the way back: parts as files of a unified patch. A removed binary file cannot be written that way.
func filesOf(ps []Part) []patch.File {
	out := []patch.File{}
	for _, p := range ps {
		f := patch.File{Old: p.Old, New: p.New}
		if p.Op == "delete" && p.Whole != "" {
			continue
		}
		if len(p.Hunk.Lines) > 0 {
			f.Hunks = []patch.Hunk{p.Hunk}
		}
		if p.Op == "mode" || p.Op == "new" && p.Exec {
			f.Mode = map[bool]string{true: "+x", false: "-x"}[p.Exec]
		}
		if k := len(out) - 1; k >= 0 && out[k].Old == f.Old && out[k].New == f.New && f.Old != "" && f.New != "" {
			out[k].Hunks = append(out[k].Hunks, f.Hunks...)
			if f.Mode != "" {
				out[k].Mode = f.Mode
			}
			continue
		}
		out = append(out, f)
	}
	return out
}

// takeZip makes the files of an archive the present state.
func (x *act) takeZip(b []byte, outer bool, label string, step int64) (int, []string, error) {
	fs, left, err := source.ReadZip(b, outer, source.Patterns(x.p.S("leave")))
	if err != nil {
		return 0, left, userErr("This archive is not taken: " + err.Error() + ".")
	}
	t := source.Tree{}
	for _, f := range fs {
		e, err := x.keep(f.Data)
		if err != nil {
			return 0, nil, err
		}
		e.Exec = f.Exec
		t[f.Path] = e
	}
	_, fresh, err := x.setState(t, "upload", label, x.p.I("head"), step)
	if err != nil {
		return 0, nil, err
	}
	if !fresh {
		return 0, left, userErr("These are exactly the files the project has already.")
	}
	return len(fs), left, nil
}

// restore goes back to an earlier state by adding a new one with the same files.
func (x *act) restore(state int64) (Row, error) {
	t, r, err := treeOf(x, x.pid(), state)
	if err != nil {
		return nil, err
	}
	step := x.Int("SELECT id FROM steps WHERE project_id=? AND status='open'", x.pid())
	_, fresh, err := x.setState(t, "restore", fmt.Sprintf("Back to state %d", r.I("n")), state, step)
	if err != nil {
		return nil, err
	}
	if !fresh {
		return nil, userErr(fmt.Sprintf("The files are the same as in state %d already.", r.I("n")))
	}
	if err := x.retrace(); err != nil {
		return nil, err
	}
	return r, x.log(step, "went back", fmt.Sprintf("The files are as they were in state %d, “%s”. Nothing was deleted: the states in between are still there.", r.I("n"), r.S("label")))
}

// retrace marks which accepted places are in the files after going back or forward.
func (x *act) retrace() error {
	rs, err := x.All("SELECT id,parent FROM states WHERE project_id=?", x.pid())
	if err != nil {
		return err
	}
	parent, in := map[int64]int64{}, map[int64]bool{}
	for _, r := range rs {
		parent[r.I("id")] = r.I("parent")
	}
	for i := x.p.I("head"); i > 0 && !in[i]; i = parent[i] {
		in[i] = true
	}
	ps, err := x.All("SELECT id,state_id,status FROM parts WHERE project_id=? AND state_id>0", x.pid())
	if err != nil {
		return err
	}
	for _, p := range ps {
		want := "undone"
		if in[p.I("state_id")] {
			want = "accepted"
		}
		if p.S("status") != want {
			if err := x.Run("UPDATE parts SET status=? WHERE id=?", want, p.I("id")); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s *service) reader(db reader, project int64) func(string) (string, error) {
	return func(h string) (string, error) { return blobOf(db, project, h) }
}

var errGone = platform.UserError("This file is not in the project.")
