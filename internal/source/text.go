package source

import (
	"archive/zip"
	"bytes"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"
	"unicode/utf8"
)

// Show makes invisible characters visible. Used for every name and line of code on a page, so that nobody approves
// something else than they see.
func Show(s string) string {
	if strings.IndexFunc(s, func(r rune) bool { return r != '\t' && hidden(r) }) < 0 {
		return s
	}
	var b strings.Builder
	for _, r := range s {
		if r != '\t' && hidden(r) {
			fmt.Fprintf(&b, "⟨%04X⟩", r)
		} else {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// ShowText is Show for a text of several lines.
func ShowText(s string) string {
	ls := strings.Split(strings.ReplaceAll(s, "\r\n", "\n"), "\n")
	for i, l := range ls {
		ls[i] = Show(l)
	}
	return strings.Join(ls, "\n")
}

var (
	oscSeq = regexp.MustCompile("\x1b[\\]PX^_][^\x07\x1b]*(?:\x07|\x1b\\\\)?")
	csiSeq = regexp.MustCompile("(?:\x1b\\[|\u009b)[0-?]*[ -/]*[@-~]")
	escSeq = regexp.MustCompile("\x1b[ -/]*[0-~]?")
)

// Plain turns the output of a program into text. Colours and commands to the terminal are dropped, and a line that was
// overwritten keeps its last form.
func Plain(s string) string {
	s = strings.ToValidUTF8(s, "\uFFFD")
	s = escSeq.ReplaceAllString(csiSeq.ReplaceAllString(oscSeq.ReplaceAllString(s, ""), ""), "")
	ls := strings.Split(strings.ReplaceAll(s, "\r\n", "\n"), "\n")
	for i, l := range ls {
		if k := strings.LastIndexByte(strings.TrimRight(l, "\r"), '\r'); k >= 0 {
			l = l[k+1:]
		}
		ls[i] = strings.Map(func(r rune) rune {
			if r != '\t' && r != 0xFFFD && hidden(r) {
				return -1
			}
			return r
		}, l)
	}
	return strings.Join(ls, "\n")
}

// Shorten keeps the beginning and the end of a long output. The end usually says what went wrong.
func Shorten(s string, n int) string {
	if len(s) <= n {
		return s
	}
	a, z := n/4, len(s)-(n-n/4)
	for a > 0 && !utf8.RuneStart(s[a]) {
		a--
	}
	for z < len(s) && !utf8.RuneStart(s[z]) {
		z++
	}
	return s[:a] + fmt.Sprintf("\n[%d characters left out]\n", z-a) + s[z:]
}

type secret struct {
	kind string
	re   *regexp.Regexp
	at   int  // the group that holds the secret
	weak bool // may be a harmless example
}

var secrets = []secret{
	{"private key", regexp.MustCompile(`(?s)-----BEGIN [A-Z ]{0,30}PRIVATE KEY-----.*?(?:-----END [A-Z ]{0,30}PRIVATE KEY-----|\z)`), 0, false},
	{"access key", regexp.MustCompile(`\b(?:AKIA|ASIA)[0-9A-Z]{16}\b`), 0, false},
	{"access token", regexp.MustCompile(`\b(?:gh[pousr]_[A-Za-z0-9]{30,}|github_pat_[A-Za-z0-9_]{40,}|glpat-[A-Za-z0-9_-]{20,}|npm_[A-Za-z0-9]{36}|xox[abeoprs]-[A-Za-z0-9-]{10,}|cairn_[0-9a-f]{40,})`), 0, false},
	{"service key", regexp.MustCompile(`\b(?:sk|pk|rk)[-_](?:live|test|proj|ant|or)?[-_]?[A-Za-z0-9_-]{20,}|\bAIza[0-9A-Za-z_-]{35}`), 0, false},
	{"signed token", regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{8,}\.eyJ[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}`), 0, false},
	{"password in an address", regexp.MustCompile(`[a-zA-Z][a-zA-Z0-9+.-]{1,20}://[^\s/:@"']{0,100}:([^\s/@"']{3,200})@`), 1, true},
	{"sign-in header", regexp.MustCompile(`(?i)\bauthorization["']?\s*[:=]\s*["']?(?:bearer|basic|token)\s+([A-Za-z0-9._~+/=-]{8,})`), 1, true},
	{"password", regexp.MustCompile(`(?i)[\w.-]{0,40}(?:password|passwd|secret|token|api[_-]?key|access[_-]?key)[\w.-]{0,40}["']?\s{0,3}(?:=>|:=|=|:)\s{0,3}["']([^"'\s]{8,200})["']`), 1, true},
	{"password", regexp.MustCompile(`(?m)\b[A-Z0-9_]{0,40}(?:PASSWORD|PASSWD|SECRET|TOKEN|API_?KEY|ACCESS_?KEY)[A-Z0-9_]{0,40}=([^\s"']{6,400})`), 1, true},
}

// inOutput is looked for only where text is masked: in code such a line is usually a variable.
var inOutput = regexp.MustCompile(`(?i)(?:[\w.-]{0,40}(?:password|passwd|secret|token|api[_-]?key|access[_-]?key)[\w.-]{0,40}=|\bpass(?:word|wd)?:\s?)([^\s"'&;]{6,400})`)

var harmless = regexp.MustCompile(`(?i)^(?:[x*.•-]+|.*(?:example|change.?me|your[-_ ]|placeholder|dummy|\$\{|\$\(|\{\{|<|%s|process\.env|os\.).*)$`)

// Found is a place that looks like a secret.
type Found struct {
	Line int
	Kind string
	Sure bool // the form alone tells: a private key or a token of a known service
}

// Find looks for secrets in a file.
func Find(s string) []Found {
	out := []Found{}
	for _, x := range secrets {
		for _, m := range x.re.FindAllStringSubmatchIndex(s, 20) {
			if x.weak && harmless.MatchString(s[m[2*x.at]:m[2*x.at+1]]) {
				continue
			}
			f := Found{1 + strings.Count(s[:m[2*x.at]], "\n"), x.kind, !x.weak}
			if len(out) == 0 || out[len(out)-1] != f {
				out = append(out, f)
			}
		}
	}
	return out
}

// Mask hides secrets in a text, and the given values wherever they stand. It returns how many places it hid.
func Mask(s string, values ...string) (string, int) {
	n := 0
	for _, v := range values {
		if len(v) >= 6 {
			if k := strings.Count(s, v); k > 0 {
				n += k
				s = strings.ReplaceAll(s, v, "[hidden]")
			}
		}
	}
	for _, x := range append(secrets[:len(secrets):len(secrets)], secret{"password", inOutput, 1, true}) {
		var b strings.Builder
		last := 0
		for _, m := range x.re.FindAllStringSubmatchIndex(s, -1) {
			i, j := m[2*x.at], m[2*x.at+1]
			if strings.HasPrefix(s[i:j], "[hidden") {
				continue
			}
			b.WriteString(s[last:i] + "[hidden: " + x.kind + "]")
			last = j
			n++
		}
		if last > 0 {
			s = b.String() + s[last:]
		}
	}
	return s, n
}

// File is one file from an archive.
type File struct {
	Path, Data string
	Exec       bool
}

// ReadZip unpacks an archive in memory. Links and everything on the lists are left out and named. The sizes in the
// archive are not trusted: unpacking stops at the limits.
func ReadZip(b []byte, outer bool, more []string) (fs []File, left []string, err error) {
	z, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
	if err != nil {
		return nil, nil, errors.New("this is not a ZIP file, or it is damaged")
	}
	if len(z.File) > 5*MostFiles {
		return nil, nil, fmt.Errorf("the archive has more than %d entries", 5*MostFiles)
	}
	top := ""
	if outer {
		for i, f := range z.File {
			a, _, ok := strings.Cut(f.Name, "/")
			if !ok || i > 0 && a != top {
				top = ""
				break
			}
			top = a
		}
		if top != "" {
			top += "/"
		}
	}
	total := int64(0)
	drop := func(p, why string) {
		if len(left) < 200 {
			left = append(left, Show(cut(p, 160))+": "+why)
		}
	}
	names := []string{}
	for _, f := range z.File {
		p := strings.TrimPrefix(f.Name, top)
		if strings.HasSuffix(f.Name, "/") || p == "" {
			continue
		}
		if !f.Mode().IsRegular() {
			drop(p, "a link or special file")
			continue
		}
		if Left(p, more) {
			drop(p, "on the list of files that stay away")
			continue
		}
		if err := CheckPath(p); err != nil {
			return nil, nil, err
		}
		if len(fs) >= MostFiles {
			return nil, nil, fmt.Errorf("more than %d files are not taken. Leave out folders that a build can make again", MostFiles)
		}
		r, err := f.Open()
		if err != nil {
			return nil, nil, fmt.Errorf("“%s” cannot be unpacked", p)
		}
		d, err := io.ReadAll(io.LimitReader(r, MostFile+1))
		_ = r.Close()
		if err != nil {
			return nil, nil, fmt.Errorf("“%s” cannot be unpacked", p)
		}
		if len(d) > MostFile {
			drop(p, "larger than 2 MB")
			if total += int64(len(d)); total > MostTotal {
				return nil, nil, errors.New("the archive becomes too large when it is unpacked")
			}
			continue
		}
		if total += int64(len(d)); total > MostTotal {
			return nil, nil, errors.New("the archive becomes too large when it is unpacked")
		}
		names = append(names, p)
		fs = append(fs, File{p, string(d), f.Mode()&0o111 != 0})
	}
	if len(fs) == 0 {
		return nil, left, errors.New("the archive has no files that can be taken")
	}
	return fs, left, CheckNames(names)
}
