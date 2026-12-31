// Package change finds the differences between two states of a project.
package change

import (
	"slices"
	"strings"

	"github.com/imranbru99/gpt-pilot-alternative-source-code/internal/patch"
	"github.com/imranbru99/gpt-pilot-alternative-source-code/internal/source"
)

// Change is the difference of one file between two states.
type Change struct {
	Op, Old, New string
	Hunks        []patch.Hunk
	Binary       bool
	Add, Del     int
	Exec, Was    bool
	Big          bool
}

// Name is the file the change is about.
func (c Change) Name() string {
	if c.New != "" {
		return c.New
	}
	return c.Old
}

// Compare lists what differs. A file that went away and came back under another name with most of its lines is
// shown as renamed.
func Compare(a, b source.Tree, read func(string) (string, error), most int) ([]Change, bool, error) {
	out := []Change{}
	gone, came := []string{}, []string{}
	for _, n := range a.Names() {
		if e, ok := b[n]; !ok {
			gone = append(gone, n)
		} else if e.Hash != a[n].Hash || e.Exec != a[n].Exec {
			out = append(out, Change{Op: "edit", Old: n, New: n})
		}
	}
	for _, n := range b.Names() {
		if _, ok := a[n]; !ok {
			came = append(came, n)
		}
	}
	for _, g := range gone {
		best, like := -1, .6
		if len(came) <= 60 && len(gone) <= 60 && a[g].Size < 200000 {
			old, err := read(a[g].Hash)
			if err != nil {
				return nil, false, err
			}
			for i, n := range came {
				if b[n].Hash == a[g].Hash {
					best = i
					break
				}
				if !patch.IsText(old) || b[n].Size > 4*a[g].Size+400 {
					continue
				}
				now, err := read(b[n].Hash)
				if err != nil {
					return nil, false, err
				}
				if l := patch.Likeness(old, now); patch.IsText(now) && l > like {
					best, like = i, l
				}
			}
		}
		if best >= 0 && a[g].Size > 0 {
			out = append(out, Change{Op: "rename", Old: g, New: came[best]})
			came = slices.Delete(came, best, best+1)
		} else {
			out = append(out, Change{Op: "delete", Old: g})
		}
	}
	for _, n := range came {
		out = append(out, Change{Op: "new", New: n})
	}
	slices.SortFunc(out, func(x, y Change) int { return strings.Compare(x.Name(), y.Name()) })
	cut := len(out) > most
	if cut {
		out = out[:most]
	}
	for i := range out {
		c := &out[i]
		var old, now string
		var err error
		if c.Old != "" {
			c.Was = a[c.Old].Exec
			if old, err = read(a[c.Old].Hash); err != nil {
				return nil, false, err
			}
		}
		if c.New != "" {
			c.Exec = b[c.New].Exec
			if now, err = read(b[c.New].Hash); err != nil {
				return nil, false, err
			}
		}
		if !patch.IsText(old) || !patch.IsText(now) {
			c.Binary = old != now
			continue
		}
		c.Hunks = patch.Diff(old, now)
		for _, h := range c.Hunks {
			x, y := h.Count()
			c.Add, c.Del = c.Add+x, c.Del+y
		}
	}
	return out, cut, nil
}

// AsPatch writes differences as a unified patch. Files that are not text are named, because a text patch cannot hold
// them.
func AsPatch(cs []Change) (fs []patch.File, binary []string) {
	for _, c := range cs {
		if c.Binary {
			binary = append(binary, c.Name())
			continue
		}
		f := patch.File{Old: c.Old, New: c.New, Hunks: c.Hunks}
		if c.New != "" && c.Exec != c.Was {
			f.Mode = map[bool]string{true: "+x", false: "-x"}[c.Exec]
		}
		fs = append(fs, f)
	}
	return
}
