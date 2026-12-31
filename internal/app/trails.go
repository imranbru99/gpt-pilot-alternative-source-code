package app

import (
	"encoding/json"
	"fmt"
	"strings"
	"unicode"

	"github.com/imranbru99/gpt-pilot-alternative-source-code/internal/platform"
	"github.com/imranbru99/gpt-pilot-alternative-source-code/internal/source"
	"github.com/imranbru99/gpt-pilot-alternative-source-code/internal/trace"
)

// wordsOf reduces a text to its words, so that the same idea in other punctuation is found again.
func wordsOf(s string) string {
	return source.Sum(strings.Join(strings.FieldsFunc(strings.ToLower(s), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) && !unicode.IsMark(r) }), " "))
}

func (x *act) trail(id int64) (Row, error) {
	r, err := x.One("SELECT * FROM trails WHERE id=? AND project_id=?", id, x.pid())
	if err == nil && r == nil {
		err = platform.ErrNotFound
	}
	return r, err
}

func (x *act) openTrail(id int64) (Row, error) {
	r, err := x.trail(id)
	if err == nil && r.S("status") != "open" {
		err = userErr("This trail is closed. It stays as it was written.")
	}
	return r, err
}

func (x *act) beginTrail(step int64, title string) (int64, error) {
	if title = line(title, 200); title == "" {
		return 0, userErr("Say what goes wrong.")
	}
	id, err := x.Insert("trails", Row{"project_id": x.pid(), "step_id": step, "user_id": x.uid, "title": title, "created_at": x.s.now()})
	if err != nil {
		return 0, err
	}
	return id, x.log(step, "began a debugging trail", title)
}

const mostClues = 400

var clueName = map[string]string{"seen": "observation", "guess": "suspicion", "try": "experiment"}

// clue adds an observation, a suspicion or an experiment. The same suspicion or experiment is refused the second time,
// with the result of the first.
func (x *act) clue(trail int64, kind, text string, parent, check int64, model bool) (int64, error) {
	if _, err := x.openTrail(trail); err != nil {
		return 0, err
	}
	name := clueName[kind]
	if name == "" {
		return 0, userErr("Choose an observation, a suspicion or an experiment.")
	}
	if text = clean(text, 4000); text == "" {
		return 0, userErr("Describe the " + name + ".")
	}
	if parent > 0 && x.Int("SELECT COUNT(*) FROM clues WHERE id=? AND trail_id=? AND kind='guess'", parent, trail) == 0 {
		return 0, platform.ErrNotFound
	}
	if x.Int("SELECT COUNT(*) FROM clues WHERE trail_id=?", trail) >= mostClues {
		return 0, userErr(fmt.Sprintf("A trail holds up to %d entries. Close it and begin a new one with what you know.", mostClues))
	}
	p := wordsOf(text)
	if o, err := x.One("SELECT * FROM clues WHERE trail_id=? AND kind=? AND print=?", trail, kind, p); err != nil {
		return 0, err
	} else if o != nil {
		if kind == "seen" {
			return o.I("id"), nil
		}
		say := map[string]string{"open": "it is still open", "out": "it was ruled out", "cause": "it was the cause", "yes": "it spoke for the suspicion", "no": "it spoke against the suspicion", "none": "it showed nothing"}[o.S("status")]
		if o.S("result") != "" {
			say += ": " + o.S("result")
		}
		return 0, userErr("This " + name + " is in the trail already, and " + strings.TrimSuffix(say, ".") + ".")
	}
	id, err := x.Insert("clues", Row{"project_id": x.pid(), "trail_id": trail, "parent": parent, "kind": kind, "user_id": x.uid, "by_model": model, "text": text, "print": p, "check_id": check, "created_at": x.s.now()})
	return id, err
}

// settle writes down the result of an experiment, or what became of a suspicion.
func (x *act) settle(id int64, status, result string) error {
	k, err := x.One("SELECT * FROM clues WHERE id=? AND project_id=?", id, x.pid())
	if err != nil {
		return err
	}
	if k == nil {
		return platform.ErrNotFound
	}
	if _, err := x.openTrail(k.I("trail_id")); err != nil {
		return err
	}
	result = clean(result, 2000)
	ok := map[string]map[string]bool{"try": {"yes": true, "no": true, "none": true}, "guess": {"out": true, "open": true}}[k.S("kind")]
	if !ok[status] {
		return userErr("Choose what came out of it.")
	}
	if status != "open" && result == "" {
		return userErr("Write in one sentence how you know. That is what saves the next person the same way.")
	}
	return x.Run("UPDATE clues SET status=?,result=?,ended_at=? WHERE id=?", status, result, x.s.now(), id)
}

func (x *act) endTrail(id, guess int64, cause, repair string, solved bool) error {
	t, err := x.openTrail(id)
	if err != nil {
		return err
	}
	cause, repair = clean(cause, 3000), clean(repair, 3000)
	st, what := "solved", "found the cause"
	if solved {
		if cause == "" || repair == "" {
			return userErr("Write down both: what the cause was, and what repaired it.")
		}
		if guess > 0 {
			if n, err := x.Changed("UPDATE clues SET status='cause',ended_at=? WHERE id=? AND trail_id=? AND kind='guess'", x.s.now(), guess, id); err != nil || n == 0 {
				return platform.ErrNotFound
			}
		}
	} else {
		if st, what = "left", "closed a trail without a result"; cause == "" {
			return userErr("Say in one sentence why the trail ends here.")
		}
	}
	if err := x.Run("UPDATE trails SET status=?,cause=?,repair=?,ended_at=? WHERE id=?", st, cause, repair, x.s.now(), id); err != nil {
		return err
	}
	return x.log(t.I("step_id"), what, t.S("title")+": "+cause)
}

// failed opens a trail for a failed check, or adds what was seen to the one that is open.
func (x *act) failed(k Row, r trace.Reading) (int64, error) {
	if x.Int("SELECT COUNT(*) FROM steps WHERE id=? AND status='open'", k.I("step_id")) == 0 {
		return 0, nil
	}
	title := line(r.Say(), 200)
	if title == "" {
		title = "“" + k.S("name") + "” fails"
	}
	id := x.Int("SELECT id FROM trails WHERE step_id=? AND status='open' ORDER BY id DESC LIMIT 1", k.I("step_id"))
	if id == 0 {
		var err error
		if id, err = x.beginTrail(k.I("step_id"), title); err != nil {
			return 0, err
		}
	}
	seen := []string{}
	for i, p := range r.Problems {
		if i == 5 {
			seen = append(seen, fmt.Sprintf("and %d more", len(r.Problems)-5))
			break
		}
		seen = append(seen, trace.Reading{Problems: []trace.Problem{p}}.Say())
	}
	if len(seen) == 0 {
		seen = []string{title}
	}
	if x.Int("SELECT COUNT(*) FROM clues WHERE trail_id=?", id) < mostClues {
		if _, err := x.clue(id, "seen", strings.Join(seen, "\n"), 0, k.I("id"), false); err != nil {
			return 0, err
		}
	}
	return id, x.Run("UPDATE checks SET trail_id=? WHERE id=?", id, k.I("id"))
}

// readOutput applies the general rules and the known causes of the workspace.
func (s *service) readOutput(db reader, ws int64, out string) trace.Reading {
	r := trace.Read(out)
	if len(r.Problems) == 0 {
		return r
	}
	ks, err := db.All("SELECT words,cause,remedy FROM causes WHERE workspace_id=? ORDER BY id DESC LIMIT 200", ws)
	if err != nil {
		return r
	}
	low := strings.ToLower(out)
	mine := []trace.Hint{}
	for _, k := range ks {
		if w := strings.ToLower(k.S("words")); w != "" && strings.Contains(low, w) && len(mine) < 4 {
			mine = append(mine, trace.Hint{Cause: k.S("cause"), Try: k.S("remedy")})
		}
	}
	r.Hints = append(mine, r.Hints...)
	return r
}

func readingOf(s string) trace.Reading {
	r := trace.Reading{}
	_ = json.Unmarshal([]byte(s), &r)
	return r
}

const mostOutput = 200 << 10

// record stores the result of a check, reads the output and opens a trail when it failed. It never runs anything.
func (x *act) record(k Row, code int64, output string, hidden, millis int64, say string) error {
	out, n := source.Mask(source.Plain(output))
	out = source.Shorten(out, mostOutput)
	r := trace.Reading{}
	st := "passed"
	if code != 0 {
		st, r = "failed", x.s.readOutput(x, x.p.I("workspace_id"), out)
	}
	j, err := json.Marshal(r)
	if err != nil {
		return err
	}
	if err := x.Run("UPDATE checks SET status=?,code=?,output=?,hidden=?,millis=?,reading=?,say=?,ended_at=? WHERE id=?", st, code, out, hidden+int64(n), max(0, millis), string(j), clean(say, 1000), x.s.now(), k.I("id")); err != nil {
		return err
	}
	if err := x.log(k.I("step_id"), "check "+st, k.S("name")); err != nil || code == 0 {
		return err
	}
	_, err = x.failed(k, r)
	return err
}

// look records what a person checked with their own eyes.
func (x *act) look(step int64, works bool, what, output string) (int64, error) {
	if _, err := x.open(step); err != nil {
		return 0, err
	}
	if what = line(what, 200); what == "" {
		return 0, userErr("Say what you looked at, so that somebody else could do the same.")
	}
	if x.p.I("head") == 0 {
		return 0, userErr("There are no files yet that could be checked.")
	}
	_, st, err := treeOf(x, x.pid(), x.p.I("head"))
	if err != nil {
		return 0, err
	}
	k := Row{"project_id": x.pid(), "step_id": step, "user_id": x.uid, "kind": "hand", "name": what, "status": "running", "state_id": x.p.I("head"), "hash": st.S("hash"), "created_at": x.s.now(), "started_at": x.s.now()}
	id, err := x.Insert("checks", k)
	if err != nil {
		return 0, err
	}
	k["id"] = id
	code := int64(1)
	if works {
		code = 0
	}
	return id, x.record(k, code, output, 0, 0, "")
}
