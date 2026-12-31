// Package source holds the rules for files that come from outside: which names are taken, what is left out, what looks
// like a secret, and how strange text is shown.
package source

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"path"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Limits of one project.
const (
	MostFiles = 4000
	MostFile  = 2 << 20
	MostTotal = 48 << 20
	mostPath  = 240
)

var reserved = strings.Fields("con prn aux nul com1 com2 com3 com4 com5 com6 com7 com8 com9 lpt1 lpt2 lpt3 lpt4 lpt5 lpt6 lpt7 lpt8 lpt9 conin$ conout$ com¹ com² com³ lpt¹ lpt² lpt³")

// hidden reports characters that change how a text looks without being visible.
func hidden(r rune) bool {
	return unicode.IsControl(r) || r >= 0x202A && r <= 0x202E || r >= 0x2066 && r <= 0x2069 || r == 0x200E || r == 0x200F || r == 0x061C || r >= 0x200B && r <= 0x200D || r == 0x2060 || r == 0xFEFF || r == 0x2028 || r == 0x2029 || r == 0xFFFD
}

// CheckPath refuses every name that could lead out of a project, or that means something else on another system.
func CheckPath(p string) error {
	no := func(why string) error {
		return fmt.Errorf("the name “%s” is not taken: %s", Show(cut(p, 120)), why)
	}
	switch {
	case p == "":
		return errors.New("a file without a name is not taken")
	case !utf8.ValidString(p):
		return no("it is not valid text")
	case len(p) > mostPath:
		return no("it is too long")
	case strings.HasPrefix(p, "/"):
		return no("it starts at the root of a disk")
	case strings.ContainsAny(p, `\:*?"<>|`):
		return no(`it contains one of \ : * ? " < > |`)
	case strings.IndexFunc(p, hidden) >= 0:
		return no("it contains invisible characters")
	}
	for _, s := range strings.Split(p, "/") {
		low := strings.ToLower(s)
		stem, _, _ := strings.Cut(low, ".")
		switch {
		case s == "" || s == "." || s == "..":
			return no("it leaves its folder")
		case strings.HasSuffix(s, ".") || strings.HasSuffix(s, " ") || strings.HasPrefix(s, " "):
			return no("a part of it begins or ends with a blank or a dot")
		case slices.Contains(reserved, strings.TrimRight(stem, " ")):
			return no("Windows keeps this name for a device")
		case low == ".git" || strings.HasPrefix(low, ".git ") || low == "git~1" || low == ".cairn":
			return no("this folder belongs to another program")
		}
	}
	return nil
}

func fold(p string) string {
	return strings.Map(func(r rune) rune { // the smallest of all letters that count as the same
		low := r
		for f := unicode.SimpleFold(r); f != r; f = unicode.SimpleFold(f) {
			low = min(low, f)
		}
		return low
	}, p)
}

// CheckNames refuses names that cannot stand next to each other on every system.
func CheckNames(ps []string) error {
	seen := make(map[string]string, len(ps))
	for _, p := range ps {
		if err := CheckPath(p); err != nil {
			return err
		}
		k := fold(p)
		if o, ok := seen[k]; ok {
			return fmt.Errorf("“%s” and “%s” differ only in large and small letters. On some systems that is one file", o, p)
		}
		seen[k] = p
	}
	folders := map[string]string{}
	for _, p := range ps {
		for d := path.Dir(p); d != "."; d = path.Dir(d) {
			k := fold(d)
			if o, ok := seen[k]; ok {
				return fmt.Errorf("“%s” is a file and a folder at the same time", o)
			}
			if o, ok := folders[k]; ok && o != d {
				return fmt.Errorf("the folders “%s” and “%s” differ only in large and small letters", o, d)
			}
			folders[k] = d
		}
	}
	return nil
}

// Always lists what never gets into a project, whatever anybody asks for.
var Always = []string{".git/", ".hg/", ".svn/", ".cairn/", "node_modules/", "__pycache__/", ".venv/", ".env", ".env.*", "*.pem", "*.key", "*.p12", "*.pfx", "*.jks", "*.keystore", "id_rsa*", "id_ed25519*", "id_ecdsa*", ".npmrc", ".netrc", ".pypirc", ".htpasswd", ".DS_Store", "Thumbs.db"}

// Left reports whether a file is left out by the fixed list or by the list of a project.
func Left(p string, more []string) bool {
	low := strings.ToLower(p)
	if b := path.Base(low); b == ".env.example" || b == ".env.sample" {
		return false
	}
	return Match(low, Always) || Match(p, more)
}

// Match reports whether one of the patterns fits. A pattern without a slash fits a name in any folder. “docs/” fits
// everything in a folder of that name, “**” any number of folders.
func Match(p string, patterns []string) bool {
	parts := strings.Split(p, "/")
	for _, pat := range patterns {
		pat = strings.TrimSpace(pat)
		if pat == "" || strings.HasPrefix(pat, "#") {
			continue
		}
		dir := strings.HasSuffix(pat, "/")
		rooted := strings.Contains(strings.TrimSuffix(pat, "/"), "/")
		want := strings.Split(strings.Trim(pat, "/"), "/")
		switch {
		case !rooted && dir:
			for _, s := range parts[:len(parts)-1] {
				if ok, _ := path.Match(want[0], s); ok {
					return true
				}
			}
		case !rooted:
			for _, s := range []string{parts[len(parts)-1]} {
				if ok, _ := path.Match(want[0], s); ok || want[0] == "**" {
					return true
				}
			}
		default:
			if dir {
				want = append(want, "**")
			}
			if along(want, parts) {
				return true
			}
		}
	}
	return false
}

func along(want, have []string) bool {
	// row by row, so that many “**” do not multiply the work
	now := make([]bool, len(have)+1)
	now[0] = true
	for _, w := range want {
		next := make([]bool, len(have)+1)
		if w == "**" {
			on := false
			for i := range now {
				on = on || now[i]
				next[i] = on
			}
		} else {
			for i, h := range have {
				if now[i] {
					next[i+1], _ = path.Match(w, h)
				}
			}
		}
		now = next
	}
	return now[len(have)]
}

// Patterns reads one pattern per line.
func Patterns(s string) []string {
	out := []string{}
	for _, l := range strings.Split(s, "\n") {
		if l = strings.TrimSpace(l); l != "" && !strings.HasPrefix(l, "#") {
			out = append(out, l)
		}
	}
	return out
}

// Entry is one file of a tree.
type Entry struct {
	Hash string `json:"h"`
	Exec bool   `json:"x,omitempty"`
	Size int64  `json:"s"`
}

// Tree is the state of all files of a project.
type Tree map[string]Entry

// Names returns the paths in order.
func (t Tree) Names() []string {
	out := make([]string, 0, len(t))
	for p := range t {
		out = append(out, p)
	}
	slices.Sort(out)
	return out
}

// Hash is the same for the same files, wherever it is worked out.
func (t Tree) Hash() string {
	h := sha256.New()
	for _, p := range t.Names() {
		fmt.Fprintf(h, "%q %s %v\n", p, t[p].Hash, t[p].Exec)
	}
	return hex.EncodeToString(h.Sum(nil))
}

// Sum is the name of a content.
func Sum(b string) string { h := sha256.Sum256([]byte(b)); return hex.EncodeToString(h[:]) }

func cut(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}
