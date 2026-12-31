package patch

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// File is one file of a unified patch. Old is empty for a new file, New for a removed one.
type File struct {
	Old, New string
	Mode     string // "+x" or "-x" when the patch changes it
	Hunks    []Hunk
}

const (
	mostFiles = 400
	mostHunks = 3000
)

var (
	hunkHead = regexp.MustCompile(`^@@ -(\d{1,9})(?:,(\d{1,9}))? \+(\d{1,9})(?:,(\d{1,9}))? @@`)
	errPatch = errors.New("no file header was found. A unified patch starts with lines such as “--- a/main.go” and “+++ b/main.go”")
)

func bad(n int, s string) error { return fmt.Errorf("line %d: %s", n+1, s) }

// unquote reads a name as git and diff write it.
func unquote(s string) (string, error) {
	if !strings.HasPrefix(s, `"`) {
		if i := strings.IndexByte(s, '\t'); i >= 0 { // a time stamp follows
			s = s[:i]
		}
		return s, nil
	}
	var b strings.Builder
	for i := 1; i < len(s); i++ {
		switch c := s[i]; c {
		case '"':
			return b.String(), nil
		case '\\':
			if i++; i >= len(s) {
				return "", errors.New("the name is not closed")
			}
			if j := strings.IndexByte(`abtnvfr"\`, s[i]); j >= 0 {
				b.WriteByte("\a\b\t\n\v\f\r\"\\"[j])
			} else if i+2 < len(s) && s[i] >= '0' && s[i] <= '3' {
				n, err := strconv.ParseUint(s[i:i+3], 8, 8)
				if err != nil {
					return "", errors.New("the name cannot be read")
				}
				b.WriteByte(byte(n))
				i += 2
			} else {
				return "", errors.New("the name cannot be read")
			}
		default:
			b.WriteByte(c)
		}
	}
	return "", errors.New("the name is not closed")
}

func quote(s string) string {
	plain := true
	for i := 0; i < len(s); i++ {
		plain = plain && s[i] > ' ' && s[i] < 127 && s[i] != '"' && s[i] != '\\'
	}
	if plain {
		return s
	}
	var b strings.Builder
	b.WriteByte('"')
	for i := 0; i < len(s); i++ {
		if c := s[i]; c >= ' ' && c < 127 && c != '"' && c != '\\' {
			b.WriteByte(c)
		} else {
			fmt.Fprintf(&b, `\%03o`, c)
		}
	}
	return b.String() + `"`
}

// Parse reads a unified patch, as written by git, diff or an editor. It is strict about counts, because a patch that
// was cut off somewhere must not be half applied.
func Parse(s string) ([]File, error) {
	ls := Split(s)
	chop := func(i int) string { return strings.TrimRight(ls[i], "\r\n") }
	out, hunks := []File{}, 0
	for i := 0; i < len(ls); {
		l := chop(i)
		git := strings.HasPrefix(l, "diff --git ")
		if !git && !(strings.HasPrefix(l, "--- ") && i+1 < len(ls) && strings.HasPrefix(ls[i+1], "+++ ")) {
			if strings.HasPrefix(l, "@@ ") {
				return nil, bad(i, "a change without a file header")
			}
			i++
			continue
		}
		f := File{}
		started, create, remove, named, moves := i, false, false, false, false
		if git {
			i++
		head:
			for ; i < len(ls); i++ {
				l = chop(i)
				k, v, _ := strings.Cut(l, " mode ")
				switch {
				case k == "new file" || k == "deleted file" || k == "old" || k == "new":
					if v != "100644" && v != "100755" && v != "100664" {
						return nil, bad(i, "links, submodules and special files are not taken")
					}
					create, remove = create || k == "new file", remove || k == "deleted file"
					if (k == "new file" || k == "new") && v == "100755" {
						f.Mode = "+x"
					} else if k == "new" {
						f.Mode = "-x"
					}
				case strings.HasPrefix(l, "rename from "), strings.HasPrefix(l, "rename to "):
					from, is := strings.CutPrefix(l, "rename from ")
					if !is {
						from = l[len("rename to "):]
					}
					n, err := unquote(from)
					if is {
						f.Old = n
					} else {
						f.New = n
					}
					if err != nil || n == "" {
						return nil, bad(i, "the name cannot be read")
					}
					named, moves = true, true
				case strings.HasPrefix(l, "copy "):
					return nil, bad(i, "copies are not taken. Send the new file as a whole")
				case strings.HasPrefix(l, "similarity ") || strings.HasPrefix(l, "dissimilarity ") || strings.HasPrefix(l, "index "):
				case strings.HasPrefix(l, "Binary files ") || strings.HasPrefix(l, "GIT binary patch"):
					return nil, bad(i, "changes of binary files are not in a text patch. Send the file with the companion")
				default:
					break head
				}
			}
		}
		if i+1 < len(ls) && strings.HasPrefix(ls[i], "--- ") && strings.HasPrefix(ls[i+1], "+++ ") {
			a, err1 := unquote(chop(i)[4:])
			b, err2 := unquote(chop(i + 1)[4:])
			if err1 != nil || err2 != nil || a == "" || b == "" {
				return nil, bad(i, "the name cannot be read")
			}
			ca, oka := strings.CutPrefix(a, "a/")
			cb, okb := strings.CutPrefix(b, "b/")
			if (oka || a == "/dev/null") && (okb || b == "/dev/null") {
				a, b = ca, cb
			}
			if a == "/dev/null" {
				a = ""
			}
			if b == "/dev/null" {
				b = ""
			}
			if a == "" && b == "" {
				return nil, bad(i, "a change without a name")
			}
			if named && (a != f.Old || b != f.New) {
				return nil, bad(i, "the names of a renamed file contradict each other")
			}
			if create && a != "" || remove && b != "" {
				return nil, bad(i, "the names do not belong to the lines before them")
			}
			f.Old, f.New = a, b
			named = true
			i += 2
			for i < len(ls) && strings.HasPrefix(ls[i], "@@ ") {
				if hunks++; hunks > mostHunks {
					return nil, bad(i, "the patch has too many places")
				}
				h, next, err := readHunk(ls, i)
				if err != nil {
					return nil, err
				}
				f.Hunks = append(f.Hunks, h)
				i = next
			}
			if len(f.Hunks) == 0 {
				return nil, bad(i-1, "a file header without changes")
			}
		}
		if !named { // an empty file or a changed mode has only the first line
			a, b, ok := gitNames(chop(started)[11:])
			if !ok {
				return nil, bad(started, "the names cannot be read")
			}
			f.Old, f.New = a, b
			if !create && !remove && f.Mode == "" {
				return nil, bad(started, "a file without changes")
			}
			if create {
				f.Old = ""
			}
			if remove {
				f.New = ""
			}
		}
		if create && remove || f.Old == "" && f.New == "" || moves && (f.Old == "" || f.New == "" || f.Old == f.New || create || remove) {
			return nil, bad(started, "the lines about this file contradict each other")
		}
		if f.New == "" || f.Old == "" && f.Mode == "-x" {
			f.Mode = "" // nothing to change
		}
		if out = append(out, f); len(out) > mostFiles {
			return nil, bad(started, "the patch has too many files")
		}
	}
	if len(out) == 0 {
		return nil, errPatch
	}
	return out, nil
}

// gitNames splits “a/x b/x”. Without quotes the line is only clear when both names are the same, which they are here.
func gitNames(s string) (string, string, bool) {
	if strings.HasPrefix(s, `"`) {
		for i := 1; i < len(s); i++ {
			if s[i] == '\\' {
				i++
			} else if s[i] == '"' {
				a, e1 := unquote(s[:i+1])
				b, e2 := unquote(strings.TrimPrefix(s[i+1:], " "))
				a, ok1 := strings.CutPrefix(a, "a/")
				b, ok2 := strings.CutPrefix(b, "b/")
				return a, b, e1 == nil && e2 == nil && ok1 && ok2 && a == b && a != ""
			}
		}
		return "", "", false
	}
	n := len(s)
	if n%2 == 0 || n < 7 || s[n/2] != ' ' || !strings.HasPrefix(s, "a/") || !strings.HasPrefix(s[n/2+1:], "b/") || s[2:n/2] != s[n/2+3:] {
		return "", "", false
	}
	return s[2 : n/2], s[n/2+3:], true
}

func readHunk(ls []string, i int) (Hunk, int, error) {
	at := i
	m := hunkHead.FindStringSubmatch(ls[i])
	if m == nil {
		return Hunk{}, 0, bad(i, "the line with @@ cannot be read")
	}
	num := func(s string) int {
		if s == "" {
			return 1
		}
		n, _ := strconv.Atoi(s)
		return n
	}
	h := Hunk{OldStart: num(m[1]), NewStart: num(m[3])}
	old, now := num(m[2]), num(m[4])
	i++
	for old > 0 || now > 0 {
		if i >= len(ls) {
			return h, 0, bad(at, "the patch ends in the middle of this change")
		}
		l := ls[i]
		if !strings.HasSuffix(l, "\n") {
			l += "\n"
		}
		op := l[:1]
		if op == "\n" || op == "\r" { // some editors remove the blank before an empty line
			op, l = " ", " "+l
		}
		switch op {
		case " ":
			old--
			now--
		case "-":
			old--
		case "+":
			now--
		case `\`:
			if err := openEnd(&h); err != nil {
				return h, 0, bad(i, err.Error())
			}
			i++
			continue
		default:
			return h, 0, bad(i, "a line of a change starts with a blank, + or -")
		}
		if old < 0 || now < 0 {
			return h, 0, bad(at, "the number of lines does not agree with the line with @@")
		}
		h.Lines = append(h.Lines, Line{op, l[1:]})
		i++
	}
	if i < len(ls) && strings.HasPrefix(ls[i], `\`) {
		if err := openEnd(&h); err != nil {
			return h, 0, bad(i, err.Error())
		}
		i++
	}
	if add, del := h.Count(); add+del == 0 {
		return h, 0, bad(at, "nothing changes here")
	}
	for k, l := range h.Lines {
		if !strings.HasSuffix(l.Text, "\n") {
			for _, n := range h.Lines[k+1:] {
				if l.Op == " " || n.Op == " " || n.Op == l.Op {
					return h, 0, bad(at, "a line follows after the end of the file")
				}
			}
		}
	}
	return h, i, nil
}

func openEnd(h *Hunk) error {
	if len(h.Lines) == 0 {
		return errors.New("a remark about the end of the file without a line before it")
	}
	l := &h.Lines[len(h.Lines)-1]
	l.Text = strings.TrimSuffix(l.Text, "\n")
	return nil
}

// Format writes a patch that git and patch can read.
func Format(fs []File) string {
	var b strings.Builder
	for _, f := range fs {
		a, z := f.Old, f.New
		if a == "" {
			a = z
		}
		if z == "" {
			z = a
		}
		fmt.Fprintf(&b, "diff --git %s %s\n", quote("a/"+a), quote("b/"+z))
		mode := map[string]string{"": "100644", "-x": "100644", "+x": "100755"}[f.Mode]
		switch {
		case f.Old == "":
			b.WriteString("new file mode " + mode + "\n")
		case f.New == "":
			b.WriteString("deleted file mode 100644\n")
		default:
			if f.Mode != "" {
				was := "100755"
				if f.Mode == "+x" {
					was = "100644"
				}
				b.WriteString("old mode " + was + "\nnew mode " + mode + "\n")
			}
			if f.Old != f.New {
				b.WriteString("rename from " + quote(f.Old) + "\nrename to " + quote(f.New) + "\n")
			}
		}
		if len(f.Hunks) == 0 {
			continue
		}
		old, now := "/dev/null", "/dev/null"
		if f.Old != "" {
			old = quote("a/" + f.Old)
		}
		if f.New != "" {
			now = quote("b/" + f.New)
		}
		b.WriteString("--- " + old + "\n+++ " + now + "\n")
		for _, h := range f.Hunks {
			fmt.Fprintf(&b, "@@ -%d,%d +%d,%d @@\n", h.OldStart, len(h.Old()), h.NewStart, len(h.New()))
			for _, l := range h.Lines {
				b.WriteString(l.Op + l.Text)
				if !strings.HasSuffix(l.Text, "\n") {
					b.WriteString("\n\\ No newline at end of file\n")
				}
			}
		}
	}
	return b.String()
}
