package source

import (
	"archive/zip"
	"bytes"
	"os"
	"strings"
	"testing"
	"time"
)

func TestPaths(t *testing.T) {
	for _, p := range []string{"main.go", "a/b c/d.txt", "ünï/日本.md", ".github/x.yml", ".gitignore", "a..b", "...x", "مرحبا/ملف.go", "İstanbul.txt", "console.go", "auxiliary/x"} {
		if err := CheckPath(p); err != nil {
			t.Error(err)
		}
	}
	for _, p := range []string{"", "/etc/passwd", "../x", "a/../../x", "a//b", "./a", "a/.", "a/", `a\b`, `..\x`, "C:/x", "c:x", "a/nul", "CON.txt", "com1", "a/LPT9.log", "a.", "a/b ", " a", "a\x00b", "a\nb", "a\u202eb", "x\u200by", "\xff", ".git/hooks/x", "a/.GIT/config", ".cairn/checks", "a/git~1/x", "a|b", "a?b", strings.Repeat("a", 241), "nul .txt", "con .x"} {
		if CheckPath(p) == nil {
			t.Errorf("%q was taken", p)
		}
	}
	for _, ps := range [][]string{{"a", "A"}, {"Straße.x", "STRAßE.x"}, {"k", "\u212a"}, {"a/b", "a"}, {"Src/a", "src/b"}, {"x/y", "X"}, {"a", "a"}} {
		if CheckNames(ps) == nil {
			t.Errorf("%q were taken", ps)
		}
	}
	if err := CheckNames([]string{"a/b", "a/c", "b", "ı", "i"}); err != nil {
		t.Error(err)
	}
}

func TestMatch(t *testing.T) {
	for _, c := range []struct {
		pat, p string
		want   bool
	}{{"*.go", "a/b.go", true}, {"*.go", "a/b.gox", false}, {"docs/", "docs/a/b", true}, {"docs/", "x/docs/a", true}, {"docs/", "docs", false}, {"a/docs/", "a/docs/x/y", true}, {"a/docs/", "b/a/docs/x", false}, {"internal/**", "internal/a/b.go", true}, {"internal/**/x.go", "internal/x.go", true}, {"/main.go", "main.go", true}, {"/main.go", "a/main.go", false}, {"**", "a/b", true}, {"#x", "#x", false}, {"[", "[", false}} {
		if c.pat == "/main.go" { // a leading slash means the top folder
			if Match(c.p, []string{c.pat}) != c.want {
				t.Errorf("%s %s", c.pat, c.p)
			}
			continue
		}
		if Match(c.p, []string{c.pat}) != c.want {
			t.Errorf("%s fits %s: %v", c.pat, c.p, !c.want)
		}
	}
	for p, want := range map[string]bool{".env": true, "a/.ENV": true, ".env.local": true, ".env.example": false, "x/id_rsa": true, "server.PEM": true, "a/node_modules/x/y.js": true, "main.go": false, "monkey.go": false} {
		if Left(p, nil) != want {
			t.Errorf("%s left out: %v", p, !want)
		}
	}
	at := time.Now()
	Match(strings.Repeat("a/", 100)+"b", []string{strings.Repeat("**/a/", 40) + "c"})
	if time.Since(at) > time.Second {
		t.Error("slow pattern")
	}
}

func TestSecrets(t *testing.T) {
	gh, aws := "gh"+"p_"+strings.Repeat("aB3", 12), "AK"+"IA"+strings.Repeat("Z", 16)
	pem := "-----BEGIN RSA PRIVATE KEY-----\nabc\ndef\n-----END RSA PRIVATE KEY-----"
	for name, c := range map[string][2]string{
		"token": {"x " + gh + " y", gh}, "aws": {"id=" + aws, aws}, "pem": {"k = `" + pem + "`", "abc"}, "open pem": {pem[:40], "abc"},
		"url": {"postgres://app:hunter22@db/x", "hunter22"}, "go": {`dbPassword := "correct-horse"`, "correct-horse"}, "env": {"DB_PASSWORD=correct-horse", "correct-horse"}, "json": {`{"api_key": "0123456789ab"}`, "0123456789ab"},
		"header": {"Authorization: Bearer abcdef123456", "abcdef123456"},
	} {
		got, n := Mask(c[0])
		if n == 0 || strings.Contains(got, c[1]) {
			t.Errorf("%s: %q", name, got)
		}
		if again, n := Mask(got); n != 0 || again != got {
			t.Errorf("%s twice: %q", name, again)
		}
		if len(Find(c[0])) == 0 {
			t.Errorf("%s was not found", name)
		}
	}
	for _, s := range []string{`password := "${DB_PASSWORD}"`, `token = "your-token-here"`, "API_KEY=<your key>", `secret: "changeme-please"`, "func token(x int) string {", `label("Password")`, "url = https://a:b/c"} {
		if f := Find(s); len(f) > 0 {
			t.Errorf("%q: %v", s, f)
		}
	}
	if got, n := Mask("the value is tulip-42, tulip-42", "tulip-42", "ab"); n != 2 || got != "the value is [hidden], [hidden]" {
		t.Error(got, n)
	}
	if f := Find("a\nb\nDB_PASSWORD=correct-horse\n"); len(f) != 1 || f[0].Line != 3 {
		t.Error(f)
	}
}

func TestOutput(t *testing.T) {
	for in, want := range map[string]string{
		"\x1b[31mred\x1b[0m": "red", "\x1b]0;title\x07x": "x", "\x1b]8;;http://evil\x1b\\link\x1b]8;;\x1b\\": "link", "10%\r50%\r100%\nend": "100%\nend", "a\r\nb": "a\nb", "a\bb\x00": "ab",
		"\x1b[2J\x1b[Hx": "x", "a\u202eb": "ab", "\xffz": "\uFFFDz", "tab\tx": "tab\tx", "\x1bPq#0\x1b\\y": "y", "\u009b31mz": "z", "end\x1b": "end",
	} {
		if got := Plain(in); got != want {
			t.Errorf("%q gave %q", in, got)
		}
	}
	if Show("if a\u202e }") != "if a⟨202E⟩ }" || Show("مرحبا\tx") != "مرحبا\tx" {
		t.Error("show")
	}
	long := Shorten(strings.Repeat("ü", 5000), 1001)
	if len(long) > 1100 || !strings.Contains(long, "left out") || strings.ContainsRune(long, 0xFFFD) {
		t.Error(len(long))
	}
}

func FuzzPlain(f *testing.F) {
	f.Add("\x1b[31m a \r b")
	f.Fuzz(func(t *testing.T, s string) {
		p := Plain(s)
		if strings.ContainsAny(p, "\x1b\x00\x07\r\b") {
			t.Fatalf("%q", p)
		}
		m, _ := Mask(p)
		if m2, n := Mask(m); n > 0 && len(m2) > 4*len(m)+100 {
			t.Fatalf("%q", m2)
		}
	})
}

func pack(t *testing.T, fs map[string]string, change func(*zip.FileHeader)) []byte {
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	for n, d := range fs {
		h := &zip.FileHeader{Name: n, Method: zip.Deflate}
		h.SetMode(0o644)
		if change != nil {
			change(h)
		}
		w, err := z.CreateHeader(h)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = w.Write([]byte(d))
	}
	_ = z.Close()
	return b.Bytes()
}

func TestZip(t *testing.T) {
	fs, left, err := ReadZip(pack(t, map[string]string{"repo-main/a.go": "a", "repo-main/.env": "X=1", "repo-main/b/": "", "repo-main/node_modules/x.js": "", "repo-main/empty": ""}, nil), true, nil)
	if err != nil || len(fs) != 2 || len(left) != 2 {
		t.Fatal(fs, left, err)
	}
	for _, f := range fs {
		if strings.Contains(f.Path, "repo-main") {
			t.Error(f.Path)
		}
	}
	for _, p := range []string{"../x", "/etc/x", `..\x`, "a/../../x", "C:/x", ".git\u200c/config", "nul"} {
		if fs, _, err := ReadZip(pack(t, map[string]string{p: "x"}, nil), false, nil); err == nil {
			t.Errorf("%q: %v", p, fs)
		}
	}
	if fs, left, _ := ReadZip(pack(t, map[string]string{"link": "/etc/passwd"}, func(h *zip.FileHeader) { h.SetMode(os.ModeSymlink | 0o777) }), false, nil); len(fs) > 0 || len(left) != 1 {
		t.Error("a link was taken")
	}
	if fs, _, err := ReadZip(pack(t, map[string]string{"run.sh": "x"}, func(h *zip.FileHeader) { h.SetMode(0o755) }), false, nil); err != nil || !fs[0].Exec {
		t.Error("the mode is lost", err)
	}
	// 80 files that unpack to 2 MB each from a few kilobytes
	bomb := map[string]string{}
	for i := range 80 {
		bomb[strings.Repeat("d", i+1)] = strings.Repeat("\x00", MostFile)
	}
	at := time.Now()
	b := pack(t, bomb, nil)
	if _, _, err := ReadZip(b, false, nil); err == nil || len(b) > 1<<20 || time.Since(at) > 20*time.Second {
		t.Error("bomb", err, len(b), time.Since(at))
	}
	if _, _, err := ReadZip([]byte("PK nonsense"), false, nil); err == nil {
		t.Error("nonsense")
	}
}
