// Package companion is the part of Cairn that runs on the computer of a developer. It reads and writes files only
// inside one folder, and it runs only commands that stand in a file of that developer, each after a yes.
package companion

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"strings"

	"github.com/imranbru99/gpt-pilot-alternative-source-code/internal/patch"
	"github.com/imranbru99/gpt-pilot-alternative-source-code/internal/source"
	"github.com/imranbru99/gpt-pilot-alternative-source-code/internal/wire"
)

const home = ".cairn"

// Folder is the folder of a project. All access goes through os.Root, so no link and no name leads out of it.
type Folder struct {
	root *os.Root
	path string
}

// Open opens a folder.
func Open(dir string) (*Folder, error) {
	r, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	if i, err := r.Lstat(home); err == nil && !i.IsDir() {
		return nil, errors.New(home + " is not a folder. Remove it first")
	}
	return &Folder{r, dir}, nil
}

// Close releases the folder.
func (f *Folder) Close() { _ = f.root.Close() }

func (f *Folder) own(name string) string { return home + "/" + name }

// keep writes one of the files of the companion itself, which nobody else should read.
func (f *Folder) keep(name string, data []byte) error {
	if err := f.root.MkdirAll(path.Dir(f.own(name)), 0o700); err != nil {
		return err
	}
	if _, err := f.root.Lstat(f.own(".gitignore")); err != nil {
		if err := f.root.WriteFile(f.own(".gitignore"), []byte("*\n"), 0o600); err != nil {
			return err
		}
	}
	tmp := f.own("tmp-" + rand.Text())
	if err := f.root.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return f.root.Rename(tmp, f.own(name))
}

func (f *Folder) load(name string, v any) error {
	b, err := f.root.ReadFile(f.own(name))
	if err != nil {
		return err
	}
	return json.Unmarshal(b, v)
}

func (f *Folder) save(name string, v any) error {
	b, err := json.MarshalIndent(v, "", " ")
	if err != nil {
		return err
	}
	return f.keep(name, b)
}

// Stays is a file that is not sent.
type Stays struct{ Path, Why string }

// Scan reads the files of the folder. Links are never followed. left names what stays here, and why.
// A file that holds a secret stays here, unless it was allowed by name, or the project has exactly this content already.
func (f *Folder) Scan(leave, with []string, base source.Tree) (source.Tree, []Stays, error) {
	t, left, total := source.Tree{}, []Stays{}, int64(0)
	err := fs.WalkDir(f.root.FS(), ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if p == "." {
			return nil
		}
		if d.IsDir() {
			if source.Left(p+"/\x01", leave) {
				return fs.SkipDir
			}
			return nil
		}
		if source.Left(p, leave) {
			return nil
		}
		no := func(why string) error {
			left = append(left, Stays{p, why})
			return nil
		}
		if !d.Type().IsRegular() {
			return no("a link or special file")
		}
		if err := source.CheckPath(p); err != nil {
			return no("its name is not taken")
		}
		i, err := d.Info()
		if err != nil {
			return err
		}
		if i.Size() > source.MostFile {
			return no("larger than 2 MB")
		}
		b, err := f.read(p)
		if err != nil {
			return err
		}
		if patch.IsText(b) && base[p].Hash != source.Sum(b) && !source.Match(p, with) {
			for _, x := range source.Find(b) {
				if x.Sure {
					return no(fmt.Sprintf("line %d holds a secret (%s). Send it with --with %q if that is wrong", x.Line, x.Kind, p))
				}
			}
		}
		if total += int64(len(b)); len(t) >= source.MostFiles || total > source.MostTotal {
			return fmt.Errorf("a project holds up to %d files and %d MB. Leave out what a build can make again, under Rules on the server", source.MostFiles, source.MostTotal>>20)
		}
		t[p] = source.Entry{Hash: source.Sum(b), Size: int64(len(b)), Exec: i.Mode()&0o111 != 0}
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	return t, left, source.CheckNames(t.Names())
}

func (f *Folder) read(p string) (string, error) {
	h, err := f.root.Open(p)
	if err != nil {
		return "", err
	}
	defer func() { _ = h.Close() }()
	if i, err := h.Stat(); err != nil || !i.Mode().IsRegular() {
		return "", fmt.Errorf("%s is not a file any more", p)
	}
	b, err := io.ReadAll(io.LimitReader(h, source.MostFile+1))
	return string(b), err
}

// plain makes sure that no part of a path is a link, so that a file is written where its name says.
func (f *Folder) plain(p string) error {
	parts := strings.Split(p, "/")
	for i := range parts {
		s, err := f.root.Lstat(strings.Join(parts[:i+1], "/"))
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		if s.Mode()&fs.ModeSymlink != 0 || i < len(parts)-1 && !s.IsDir() || i == len(parts)-1 && !s.Mode().IsRegular() {
			return fmt.Errorf("%s is a link or not a file. Nothing is written there", source.Show(strings.Join(parts[:i+1], "/")))
		}
	}
	return nil
}

// put replaces a file as a whole. was is what the file held when it was looked at: if it holds something else by now,
// nothing is written.
func (f *Folder) put(p, data string, exec bool, was string) error {
	if err := f.still(p, was); err != nil {
		return err
	}
	if err := f.root.MkdirAll(path.Dir(p), 0o755); err != nil {
		return err
	}
	tmp := f.own("tmp-" + rand.Text())
	mode := fs.FileMode(0o644)
	if exec {
		mode = 0o755
	}
	if err := f.root.WriteFile(tmp, []byte(data), mode); err != nil {
		return err
	}
	if err := f.root.Chmod(tmp, mode); err != nil {
		return err
	}
	return f.root.Rename(tmp, p)
}

func (f *Folder) still(p, was string) error {
	if err := f.plain(p); err != nil {
		return err
	}
	b, err := f.read(p)
	switch {
	case errors.Is(err, fs.ErrNotExist) && was == "":
		return nil
	case err != nil:
		return err
	case was == "" || source.Sum(b) != was:
		return fmt.Errorf("%s was changed a moment ago. Try again", p)
	}
	return nil
}

func (f *Folder) drop(p, was string) error {
	if err := f.still(p, was); err != nil {
		return err
	}
	if err := f.root.Remove(p); err != nil {
		return err
	}
	for d := path.Dir(p); d != "."; d = path.Dir(d) { // a folder goes only when it is empty
		if f.root.Remove(d) != nil {
			break
		}
	}
	return nil
}

// Command is a check a developer allows on this computer.
type Command struct {
	Name, Line string
	Args       []string
}

// ReadChecks reads the file with the allowed commands: “name: command” on each line.
func ReadChecks(s string) ([]Command, error) {
	out := []Command{}
	for i, l := range strings.Split(s, "\n") {
		if l = strings.TrimSpace(l); l == "" || strings.HasPrefix(l, "#") {
			continue
		}
		n, c, ok := strings.Cut(l, ":")
		n, c = strings.TrimSpace(n), strings.TrimSpace(c)
		if !ok || !wire.CheckName(n) || c == "" {
			return nil, fmt.Errorf("line %d: write “name: command”. A name has small letters, digits, dots and dashes", i+1)
		}
		a, err := split(c)
		if err != nil {
			return nil, fmt.Errorf("line %d: %w", i+1, err)
		}
		for _, o := range out {
			if o.Name == n {
				return nil, fmt.Errorf("line %d: the name %s is there twice", i+1, n)
			}
		}
		out = append(out, Command{n, c, a})
	}
	return out, nil
}

// split cuts a command into its words. No shell is involved, so nothing in it is ever expanded.
func split(s string) ([]string, error) {
	out, b, in, has := []string{}, strings.Builder{}, rune(0), false
	esc := false
	for _, r := range s {
		switch {
		case esc:
			b.WriteRune(r)
			esc = false
		case r == '\\' && in != '\'':
			esc, has = true, true
		case in != 0 && r == in:
			in = 0
		case in != 0:
			b.WriteRune(r)
		case r == '\'' || r == '"':
			in, has = r, true
		case r == ' ' || r == '\t':
			if has {
				out = append(out, b.String())
				b.Reset()
				has = false
			}
		case strings.ContainsRune("|&;<>`$", r):
			return nil, fmt.Errorf("“%c” has a meaning only in a shell, and none is used here. Put the command into a script and allow the script", r)
		default:
			b.WriteRune(r)
			has = true
		}
	}
	if in != 0 || esc {
		return nil, errors.New("a quotation mark is not closed")
	}
	if has {
		out = append(out, b.String())
	}
	if len(out) == 0 || out[0] == "" {
		return nil, errors.New("the command is empty")
	}
	return out, nil
}

const firstChecks = `# Commands that may be run as checks on this computer, one on each line: name: command
# Your team sees this list, and can ask for a check by its name. Nothing starts before you typed yes. No shell is used.
`

func (f *Folder) checks() ([]Command, error) {
	b, err := f.root.ReadFile(f.own("checks"))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	cs, err := ReadChecks(string(b))
	if err != nil {
		return nil, fmt.Errorf("%s, %w", f.own("checks"), err)
	}
	return cs, nil
}
