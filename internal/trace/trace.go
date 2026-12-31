// Package trace reads the output of compilers, test programs and crashed programs by fixed rules: what went wrong, in
// which file and line, and what usually causes it. It needs no language model and keeps nothing.
package trace

import (
	"regexp"
	"strconv"
	"strings"
)

// Place is a spot in the source code that the output names.
type Place struct {
	File string `json:"file"`
	Line int    `json:"line,omitempty"`
	Col  int    `json:"col,omitempty"`
	Func string `json:"func,omitempty"`
	Text string `json:"text,omitempty"`
	Ours bool   `json:"ours"` // not a file of the language or of a package
}

// Problem is one thing that went wrong.
type Problem struct {
	Kind    string  `json:"kind"` // panic, exception, failed test, does not compile
	Name    string  `json:"name,omitempty"`
	Message string  `json:"message"`
	Places  []Place `json:"places,omitempty"`
}

// Hint is a known cause.
type Hint struct {
	Cause string `json:"cause"`
	Try   string `json:"try"`
}

// Reading is what the rules found in an output.
type Reading struct {
	Lang     string    `json:"lang,omitempty"`
	Problems []Problem `json:"problems"`
	Hints    []Hint    `json:"hints"`
}

// Say is the reading in one line.
func (r Reading) Say() string {
	if len(r.Problems) == 0 {
		return ""
	}
	p := r.Problems[0]
	s := p.Kind
	if p.Name != "" {
		s += " " + p.Name
	}
	if p.Message != "" {
		s += ": " + p.Message
	}
	for _, q := range p.Places {
		if q.Ours {
			s += " (" + q.File
			if q.Line > 0 {
				s += ":" + strconv.Itoa(q.Line)
			}
			return s + ")"
		}
	}
	return s
}

const (
	mostProblems = 30
	mostPlaces   = 40
	mostLines    = 20000
	mostLine     = 2000
)

var (
	goPanic   = regexp.MustCompile(`^(?:panic: |fatal error: )(.*)$`)
	goTest    = regexp.MustCompile(`^\s*--- FAIL: (\S+)`)
	goAt      = regexp.MustCompile(`^\s+(\S.*\.go):(\d+)(?: \+0x[0-9a-f]+)?$`)
	goFunc    = regexp.MustCompile(`^(?:created by )?([\w./%*()·\[\]-]+?)(?:\(.*\)|\{.*\})?(?: in goroutine \d+)?$`)
	goBuild   = regexp.MustCompile(`^(?:vet: )?(\S[^:]*\.go):(\d+)(?::(\d+))?: (.+)$`)
	goTestAt  = regexp.MustCompile(`^\s+([^\s:/\\]+\.go):(\d+): (.*)$`)
	pyFile    = regexp.MustCompile(`^\s*File "([^"]+)", line (\d+)(?:, in (.+))?$`)
	pyErr     = regexp.MustCompile(`^((?:[A-Za-z_][\w]*\.)*[A-Za-z_]\w*(?:Error|Exception|Warning|Interrupt|Exit|Iteration|Timeout|NotFound|DoesNotExist))(?:: (.*))?$`)
	pyTest    = regexp.MustCompile(`^(?:FAILED|ERROR) ([^\s:]+\.py)(?:::(\S+))?(?: - (.*))?$`)
	pyShort   = regexp.MustCompile(`^([^\s:]+\.py):(\d+): (\w*(?:Error|Exception|Failed|AssertionError)\w*)?.*$`)
	pyE       = regexp.MustCompile(`^E\s{2,}(\S.*)$`)
	jsErr     = regexp.MustCompile(`^(?:Uncaught |\[?[Uu]nhandled[^:]{0,60}: )?((?:[A-Z]\w*)?(?:Error|Exception))(?: \[(\w+)\])?: (.*)$`)
	jsAt      = regexp.MustCompile(`^\s+at (?:(?:async )?(.+?) \()?((?:file://|node:|webpack:)?[^()\s][^()]*?):(\d+):(\d+)\)?$`)
	jsHead    = regexp.MustCompile(`^(?:file://)?(/?[^\s:]+\.(?:[cm]?[jt]sx?)):(\d+)$`)
	tsBuild   = regexp.MustCompile(`^(\S[^():]*\.[cm]?tsx?)(?:\((\d+),(\d+)\)|:(\d+):(\d+))(?: -)?:? error (TS\d+): (.*)$`)
	javaErr   = regexp.MustCompile(`^(?:Exception in thread "[^"]*" |Caused by: )?((?:[a-z_][\w]*\.)+[A-Z][\w$]*)(?:: (.*))?$`)
	javaAt    = regexp.MustCompile(`^\s+at ((?:[\w$]+(?:\.|/))+)?([\w$]+\.[\w$<>]+)\((?:([\w$]+\.(?:java|kt|scala|groovy)):(\d+)|[^)]*)\)`)
	javaBuild = regexp.MustCompile(`^(?:\[ERROR\] )?(\S[^:\[]*\.(?:java|kt)):(?:\[)?(\d+)(?:,(\d+)\])?:? (?:error: )?(.+)$`)
	general   = regexp.MustCompile(`^\s*(?:-->\s*)?((?:[A-Za-z]:)?[^\s:()'"]+\.[A-Za-z][A-Za-z0-9]{0,7}):(\d+)(?::(\d+))?(?:[:\s]\s*(.*))?$`)
	failWord  = regexp.MustCompile(`(?i)\b(?:error|fatal|failed|failure|exception|cannot|not found|denied|refused)\b`)
)

func num(s string) int { n, _ := strconv.Atoi(s); return n }

func ours(f string) bool {
	low := strings.ToLower(strings.ReplaceAll(f, `\`, "/"))
	for _, s := range []string{"/usr/", "/lib/python", "site-packages/", "dist-packages/", "node_modules/", "node:", "/pkg/mod/", "/go/src/", "/rustc/", "<", "webpack:", "/.cargo/", "/vendor/", "internal/modules/", "_pytest/", "/.local/go/"} {
		if strings.Contains(low, s) {
			return false
		}
	}
	return true
}

func place(f, line, col, fn string) Place {
	f = strings.TrimPrefix(f, "file://")
	return Place{File: f, Line: num(line), Col: num(col), Func: fn, Ours: ours(f)}
}

type reader struct {
	r   Reading
	cur *Problem
}

func (x *reader) lang(l string) {
	if x.r.Lang == "" {
		x.r.Lang = l
	}
}

func (x *reader) add(p Problem) *Problem {
	if len(x.r.Problems) >= mostProblems {
		x.cur = &Problem{}
		return x.cur
	}
	x.r.Problems = append(x.r.Problems, p)
	x.cur = &x.r.Problems[len(x.r.Problems)-1]
	return x.cur
}

func (x *reader) at(p Place) {
	if x.cur != nil && len(x.cur.Places) < mostPlaces {
		x.cur.Places = append(x.cur.Places, p)
	}
}

// Read looks through an output. The text should be free of control characters already.
func Read(s string) Reading {
	x := &reader{r: Reading{Problems: []Problem{}, Hints: []Hint{}}}
	ls := strings.Split(s, "\n")
	if len(ls) > mostLines {
		ls = append(ls[:mostLines/2:mostLines/2], ls[len(ls)-mostLines/2:]...)
	}
	for i, l := range ls {
		if l = strings.TrimRight(l, " \t\r"); len(l) > mostLine {
			l = strings.ToValidUTF8(l[:mostLine], "")
		}
		ls[i] = l
	}
	for i := 0; i < len(ls); i++ {
		l := ls[i]
		if l == "" {
			continue
		}
		switch {
		case strings.HasPrefix(l, "Traceback (most recent call last)"):
			i = x.python(ls, i+1)
		case pyFile.MatchString(l): // a syntax error has no “Traceback”
			i = x.python(ls, i)
		case goPanic.MatchString(l):
			i = x.goroutine(ls, i)
		default:
			x.one(ls, i)
		}
	}
	x.general(ls)
	x.r.Hints = hints(s, x.r)
	return x.r
}

// python reads the frames and the last line of a traceback.
func (x *reader) python(ls []string, i int) int {
	x.lang("Python")
	p := Problem{Kind: "exception"}
	for ; i < len(ls); i++ {
		l := ls[i]
		if m := pyFile.FindStringSubmatch(l); m != nil {
			q := place(m[1], m[2], "", m[3])
			if i+1 < len(ls) && strings.HasPrefix(ls[i+1], "    ") && !pyFile.MatchString(ls[i+1]) {
				q.Text = strings.TrimSpace(ls[i+1])
				i++
			}
			if len(p.Places) < mostPlaces {
				p.Places = append(p.Places, q)
			}
			continue
		}
		if strings.HasPrefix(l, " ") || l == "" {
			continue
		}
		if m := pyErr.FindStringSubmatch(l); m != nil {
			p.Name, p.Message = m[1], m[2]
		} else {
			p.Message = l
			i--
		}
		break
	}
	// the innermost place is the most useful one
	for a, b := 0, len(p.Places)-1; a < b; a, b = a+1, b-1 {
		p.Places[a], p.Places[b] = p.Places[b], p.Places[a]
	}
	x.add(p)
	return i
}

func (x *reader) goroutine(ls []string, i int) int {
	x.lang("Go")
	msg := goPanic.FindStringSubmatch(ls[i])[1]
	msg, _, _ = strings.Cut(msg, " [recovered")
	x.add(Problem{Kind: "panic", Message: msg})
	seen := 0
	for i++; i < len(ls); i++ {
		l := ls[i]
		if strings.HasPrefix(l, "goroutine ") {
			if seen++; seen > 1 {
				for i+1 < len(ls) && !strings.HasPrefix(ls[i+1], "FAIL") && !strings.HasPrefix(ls[i+1], "exit status") {
					i++
				}
				return i
			}
			continue
		}
		if strings.HasPrefix(l, "FAIL") || strings.HasPrefix(l, "exit status") {
			return i - 1
		}
		if m := goAt.FindStringSubmatch(l); m != nil {
			fn := ""
			if f := goFunc.FindStringSubmatch(ls[i-1]); f != nil {
				fn = f[1][strings.LastIndex(f[1], "/")+1:]
			}
			x.at(place(m[1], m[2], "", fn))
		}
	}
	return i
}

func (x *reader) one(ls []string, i int) {
	l := ls[i]
	if m := goTest.FindStringSubmatch(l); m != nil {
		x.lang("Go")
		p := x.add(Problem{Kind: "failed test", Name: m[1]})
		if i+1 < len(ls) {
			if n := goTestAt.FindStringSubmatch(ls[i+1]); n != nil {
				p.Message = n[3]
			}
		}
		return
	}
	if m := goTestAt.FindStringSubmatch(l); m != nil {
		x.at(place(m[1], m[2], "", ""))
		return
	}
	if m := tsBuild.FindStringSubmatch(l); m != nil {
		x.lang("TypeScript")
		x.add(Problem{Kind: "does not compile", Name: m[6], Message: m[7], Places: []Place{place(m[1], m[2]+m[4], m[3]+m[5], "")}})
		return
	}
	if m := goBuild.FindStringSubmatch(l); m != nil {
		x.lang("Go")
		x.add(Problem{Kind: "does not compile", Message: m[4], Places: []Place{place(m[1], m[2], m[3], "")}})
		return
	}
	if m := javaBuild.FindStringSubmatch(l); m != nil {
		x.lang("Java")
		x.add(Problem{Kind: "does not compile", Message: m[4], Places: []Place{place(m[1], m[2], m[3], "")}})
		return
	}
	if m := javaAt.FindStringSubmatch(l); m != nil && m[3] != "" {
		pkg := m[1]
		q := Place{File: m[3], Line: num(m[4]), Func: m[2]}
		if k := strings.LastIndex(pkg, "/"); k >= 0 {
			pkg = pkg[k+1:]
		}
		q.File = strings.ReplaceAll(pkg, ".", "/") + m[3]
		q.Ours = true
		for _, s := range []string{"java.", "javax.", "jdk.", "sun.", "org.junit.", "org.springframework.", "org.apache.", "kotlin.", "scala."} {
			q.Ours = q.Ours && !strings.HasPrefix(pkg, s)
		}
		x.lang("Java")
		if x.cur == nil {
			x.add(Problem{Kind: "exception"})
		}
		x.at(q)
		return
	}
	if m := jsAt.FindStringSubmatch(l); m != nil {
		x.lang("JavaScript")
		if x.cur == nil {
			x.add(Problem{Kind: "exception"})
		}
		x.at(place(m[2], m[3], m[4], m[1]))
		return
	}
	if m := jsErr.FindStringSubmatch(l); m != nil {
		p := Problem{Kind: "exception", Name: m[1], Message: m[3]}
		if m[2] != "" {
			p.Name += " " + m[2]
		}
		for k := i - 1; k >= 0 && k > i-6; k-- { // node prints the place before the message
			if h := jsHead.FindStringSubmatch(ls[k]); h != nil {
				p.Places = append(p.Places, place(h[1], h[2], "", ""))
				x.lang("JavaScript")
			}
		}
		x.add(p)
		return
	}
	if m := javaErr.FindStringSubmatch(l); m != nil && (strings.HasPrefix(l, "Exception in") || strings.HasPrefix(l, "Caused by") || i+1 < len(ls) && javaAt.MatchString(ls[i+1])) {
		x.lang("Java")
		p := Problem{Kind: "exception", Name: m[1], Message: m[2]}
		if strings.HasPrefix(l, "Caused by") {
			p.Kind = "caused by"
		}
		x.add(p)
		return
	}
	if m := pyTest.FindStringSubmatch(l); m != nil {
		x.lang("Python")
		for _, p := range x.r.Problems { // the summary repeats what was shown above
			if p.Kind == "failed test" && p.Name == m[2] {
				return
			}
		}
		x.add(Problem{Kind: "failed test", Name: m[2], Message: m[3], Places: []Place{place(m[1], "", "", "")}})
		return
	}
	if m := pyE.FindStringSubmatch(l); m != nil {
		x.lang("Python")
		if x.cur == nil || x.cur.Kind != "failed test" {
			x.add(Problem{Kind: "failed test", Message: m[1]})
		}
		return
	}
	if m := pyShort.FindStringSubmatch(l); m != nil && x.r.Lang == "Python" {
		x.at(place(m[1], m[2], "", ""))
	}
}

// general takes “file:line: message”, as most compilers write it, when no other rule found anything.
func (x *reader) general(ls []string) {
	if len(x.r.Problems) > 0 {
		return
	}
	for _, l := range ls {
		if m := general.FindStringSubmatch(l); m != nil && len(x.r.Problems) < mostProblems {
			x.add(Problem{Kind: "problem", Message: strings.TrimSpace(m[4]), Places: []Place{place(m[1], m[2], m[3], "")}})
		}
	}
	if len(x.r.Problems) > 0 {
		return
	}
	for _, l := range ls { // at least the line that says it
		if failWord.MatchString(l) {
			x.add(Problem{Kind: "problem", Message: strings.TrimSpace(l)})
			return
		}
	}
}

type cause struct {
	re         *regexp.Regexp
	cause, try string
}

func c(re, why, try string) cause { return cause{regexp.MustCompile(re), why, try} }

var known = []cause{
	c(`invalid memory address or nil pointer dereference|NullPointerException|Cannot read propert(?:y|ies) .*of (?:undefined|null)|'NoneType' object|(?:undefined|null) is not an object`, "Something is used before it has a value.", "Go to the first place in your own files and check each value in that line. Where does the empty one come from: a missing entry, an ignored error, a wrong order?"),
	c(`index out of range|IndexError|ArrayIndexOutOfBounds|IndexOutOfBounds|slice bounds out of range`, "A list is shorter than the code expects.", "Print the length just before the line. Look for “<=” that should be “<”, and for the empty list."),
	c(`assignment to entry in nil map`, "A map was declared but never made.", "Create it with make(map[…]…) where the value is built, not where it is used."),
	c(`concurrent map (?:read|writes|iteration)|DATA RACE|ConcurrentModificationException|dictionary changed size during iteration`, "Something is changed while somebody else reads it.", "Guard the value with one lock, or collect the changes and apply them after the loop."),
	c(`all goroutines are asleep - deadlock`, "Everybody waits for somebody.", "Look for a channel that nobody closes, a missing Done, or a lock that is taken twice in one call."),
	c(`imported and not used|declared and not used`, "A leftover of the last change.", "Remove the name, or use it. Often it shows that a line got lost."),
	c(`undefined: |cannot find symbol|NameError|is not defined|Cannot find name|undeclared|unresolved (?:reference|import)`, "A name is not known at this place.", "Check the spelling, the import, and whether the file that defines it belongs to the same package and build."),
	c(`KeyError`, "The key is not in the dictionary.", "Print the keys that are there. Compare large and small letters, blanks and types: 1 and \"1\" are two keys."),
	c(`ModuleNotFoundError|Cannot find module|no required module provides|package .* is not in std|ERR_MODULE_NOT_FOUND|package .* does not exist|ClassNotFoundException|NoClassDefFoundError`, "A package is not installed, or not where this program looks.", "Install it for the same environment that runs the check, and compare the name in the import with the name in the package list."),
	c(`import cycle not allowed|circular import|partially initialized module`, "Two files need each other.", "Move what both use into a third one."),
	c(`IndentationError|TabError|SyntaxError|unexpected token|expected ';'|unexpected newline`, "The file cannot be read as code.", "Look at the line before the reported one as well. A bracket or a quote is often left open there."),
	c(`cannot use .* as .* value|TypeError|incompatible types|is not assignable to type|ClassCastException|mismatched types`, "A value has another type than the code expects.", "Find where the value is made. Convert it there, not where it is used."),
	c(`does not implement|missing method|is abstract|does not override`, "A type lacks a method that is asked for.", "Compare name, parameters and results letter by letter, and whether the method belongs to the pointer or the value."),
	c(`ECONNREFUSED|connection refused|ConnectionRefusedError|Connection refused`, "Nobody listens at that address.", "Is the service started, on this port, and reachable from where the check runs? In a container, localhost is the container."),
	c(`EADDRINUSE|address already in use`, "Another program has the port.", "Stop the earlier run, or let the test choose a free port."),
	c(`ENOENT|no such file or directory|FileNotFoundError|NoSuchFileException`, "A file is not where the program looks.", "Paths count from the folder in which the program was started. Print it, and compare."),
	c(`EACCES|permission denied|PermissionError|AccessDenied`, "The program may not read, write or run this.", "Look at owner and mode of the file, and at the account the program runs under."),
	c(`context deadline exceeded|ETIMEDOUT|TimeoutError|i/o timeout|timed out|SocketTimeout`, "Something took longer than it was allowed to.", "Measure how long it takes alone. Raise the limit only if the work is really that long."),
	c(`out of memory|OutOfMemoryError|MemoryError|heap out of memory|signal: killed`, "The program ran out of memory.", "Look for something that only grows, and for a file or an answer that is read as a whole."),
	c(`stack overflow|StackOverflowError|maximum recursion depth|Maximum call stack`, "A function calls itself without an end.", "Which input never reaches the last case?"),
	c(`database is locked|deadlock detected|could not serialize`, "Two writers met in the database.", "Keep the transaction short and always take the tables in the same order."),
	c(`no such table|relation .* does not exist|no such column|Unknown column`, "The database has another form than the code.", "Did the migration run, and against this database?"),
	c(`certificate|x509|CERT_|SSL`, "The certificate of the other side is not accepted.", "Check the name, the date, and whether the issuer is known on this machine."),
	c(`command not found|executable file not found|is not recognized as`, "The program is not installed or not in the path.", "Call it by hand in the same shell. A service has another path than your terminal."),
	c(`(?i)\bexpected\b.*\b(?:got|actual|received)\b|\bgot\b.*\bwant\b|\bwant\b.*\bgot\b|AssertionError|ComparisonFailure`, "The result is another one than the test expects.", "Decide first which of the two is right. Compare them sign by sign: blanks, line ends, order, time zone."),
	c(`[Nn]o space left on device|ENOSPC`, "The disk is full.", "Look for old builds and logs."),
}

func hints(s string, r Reading) []Hint {
	if len(r.Problems) == 0 {
		return []Hint{}
	}
	if len(s) > 400000 {
		s = strings.ToValidUTF8(s[len(s)-400000:], "")
	}
	out := []Hint{}
	for _, k := range known {
		if len(out) < 4 && k.re.MatchString(s) {
			out = append(out, Hint{k.cause, k.try})
		}
	}
	return out
}

// Resolve finds the file of a project that a place means. Outputs name files from the root of a disk, from a folder of
// the project, or only by their last part. An answer is given only if exactly one file fits best.
func Resolve(file string, names []string) string {
	f := strings.Trim(strings.ReplaceAll(file, `\`, "/"), "/")
	f = strings.TrimPrefix(f, "./")
	best, many, long := "", false, 0
	for _, n := range names {
		k := 0
		switch {
		case n == f:
			return n
		case strings.HasSuffix(f, "/"+n):
			k = len(n)
		case strings.HasSuffix(n, "/"+f):
			k = len(f)
		}
		if k > long {
			best, many, long = n, false, k
		} else if k > 0 && k == long {
			many = true
		}
	}
	if many {
		return ""
	}
	return best
}
