package app

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/imranbru99/gpt-pilot-alternative-source-code/internal/patch"
	"github.com/imranbru99/gpt-pilot-alternative-source-code/internal/platform"
	"github.com/imranbru99/gpt-pilot-alternative-source-code/internal/source"
	"github.com/imranbru99/gpt-pilot-alternative-source-code/internal/wire"
)

// play performs the demo as a small play: every line goes through the same functions as real work, on a clock that
// starts some days ago. So states, checks and the logbook are the real thing.
type play struct {
	s     *service
	ws    Row
	who   map[string]int64
	clock int64
	p     int64
	err   error
}

func (p *play) on(who string, fn func(*act) error) {
	if p.err != nil {
		return
	}
	if p.err = p.s.own(p.who[who], p.p, fn); p.err != nil {
		p.err = fmt.Errorf("demo, %s: %w", who, p.err)
	}
	p.clock += 300
}

func (p *play) begin(who, title, aim string, private bool, files map[string]string) {
	if p.err != nil {
		return
	}
	if p.p, p.err = p.s.create(p.ws, p.who[who], title, aim, "dist/\n*.log", private); p.err != nil {
		return
	}
	p.on(who, func(x *act) error {
		t := source.Tree{}
		for n, d := range files {
			e, err := x.keep(d)
			if err != nil {
				return err
			}
			e.Exec = strings.HasSuffix(n, ".sh")
			t[n] = e
		}
		if _, _, err := x.setState(t, "companion", "First files", 0, 0); err != nil {
			return err
		}
		return x.log(0, "sent files", "First files")
	})
}

func (p *play) plan(who string, ps ...Plan) (out []int64) {
	for _, q := range ps {
		p.on(who, func(x *act) error {
			id, err := x.addStep(q)
			out = append(out, id)
			return err
		})
	}
	return out
}

func (p *play) open(who string, step int64) {
	p.on(who, func(x *act) error { return x.openStep(step) })
}

// patch proposes new texts for files and returns the patch.
func (p *play) patch(who string, step int64, title, why string, files map[string]string) (id int64) {
	p.on(who, func(x *act) error {
		t, err := x.files()
		if err != nil {
			return err
		}
		ps, names := []Part{}, source.Tree{}
		for n := range files {
			names[n] = source.Entry{}
		}
		for _, n := range names.Names() {
			if e, ok := t[n]; ok {
				old, err := blobOf(x, x.pid(), e.Hash)
				if err != nil {
					return err
				}
				for _, h := range patch.Diff(old, files[n]) {
					ps = append(ps, Part{Op: "edit", Old: n, New: n, Hunk: h})
				}
			} else {
				ps = append(ps, Part{Op: "new", New: n, Hunk: patch.Diff("", files[n])[0]})
			}
		}
		id, _, err = x.propose(step, Offer{Title: title, Why: why, Parts: ps})
		return err
	})
	return id
}

// take accepts the places with these numbers, or all of them.
func (p *play) take(who string, id int64, ns ...int64) {
	p.on(who, func(x *act) error {
		rs, err := x.All("SELECT id,n FROM parts WHERE patch_id=?", id)
		if err != nil {
			return err
		}
		pick := []int64{}
		for _, r := range rs {
			if len(ns) == 0 {
				pick = append(pick, r.I("id"))
			}
			for _, n := range ns {
				if n == r.I("n") {
					pick = append(pick, r.I("id"))
				}
			}
		}
		_, err = x.accept(id, pick)
		return err
	})
}

// check records what a companion would have sent.
func (p *play) check(who string, step, device int64, name string, code int64, out string, millis int64) {
	p.on(who, func(x *act) error {
		if err := x.ask(step, device, name); err != nil {
			return err
		}
		k, err := x.One("SELECT * FROM checks WHERE companion_id=? AND status='waiting'", device)
		if err != nil {
			return err
		}
		_, st, err := treeOf(x, x.pid(), x.p.I("head"))
		if err != nil {
			return err
		}
		if err := x.Run("UPDATE checks SET status='running',state_id=?,hash=?,started_at=? WHERE id=?", st.I("id"), st.S("hash"), p.clock, k.I("id")); err != nil {
			return err
		}
		return x.record(k, code, out, 0, millis, "")
	})
}

func (p *play) wait(minutes int64) { p.clock += 60 * minutes }

// Seed fills the demo workspace.
func Seed(a *platform.App, ws, _ int64) error {
	s := newService(context.Background(), a)
	w, err := a.DB.One("SELECT * FROM workspaces WHERE id=?", ws)
	if err != nil {
		return err
	}
	p := &play{s: s, ws: w, who: map[string]int64{}, clock: platform.Now() - 4*86400}
	s.now = func() int64 { return min(p.clock, platform.Now()) }
	for _, k := range []string{"owner", "manager", "editor", "viewer"} {
		p.who[k] = a.DB.Int("SELECT id FROM users WHERE email=?", k+"@demo.test")
	}
	if err := s.starter(ws, p.who["owner"]); err != nil {
		return err
	}
	for _, r := range []Row{
		{"words": "want 00:", "cause": "Something counts minutes of one day and forgets the next one.", "remedy": "Follow the time from the clock to the comparison. Where does a new day begin?"},
		{"words": "tidetable: 429", "cause": "The tide service allows 60 requests an hour from one address.", "remedy": "Use the saved table in testdata, not the service, in every test."},
	} {
		r["workspace_id"], r["created_at"] = ws, s.now()
		if _, err := a.DB.Insert("causes", r); err != nil {
			return err
		}
	}
	p.private()
	p.paused()
	p.harbour()
	return p.err
}

func (p *play) harbour() {
	p.clock = platform.Now() - 3*86400
	files := map[string]string{"go.mod": demoMod, "main.go": demoMain1, "board/next.go": demoNext1, "board/next_test.go": demoTest1, "README.md": demoReadme1, "web/board.html": demoHTML, "run.sh": "#!/bin/sh\nexec go run . \"$@\"\n"}
	p.begin("manager", "Harbour board", "A board at the pier that shows the next ferry. It has to be right at any hour, also around midnight, and readable from ten metres away.", false, files)
	p.on("manager", func(x *act) error {
		return x.Run("UPDATE projects SET rate=6000,need_review=1,max_cost=2000 WHERE id=?", x.pid())
	})
	var dev int64
	p.on("manager", func(x *act) error {
		if _, err := x.addCompanion("mahin-laptop"); err != nil {
			return err
		}
		dev = x.Int("SELECT MAX(id) FROM companions WHERE project_id=?", x.pid())
		b, err := json.Marshal([]wire.Check{{Name: "test", Command: "go test ./..."}, {Name: "vet", Command: "go vet ./..."}})
		if err != nil {
			return err
		}
		return x.Run("UPDATE companions SET checks=?,version=?,seen_at=? WHERE id=?", string(b), wire.Version, platform.Now()-1500, dev)
	})
	st := p.plan("manager",
		Plan{Title: "The board names the pier", Aim: "People stand at the wrong pier. The first line should say where they are. No other change.", Proof: "Start the program and read the first line."},
		Plan{Title: "A test shortly before midnight", Aim: "Last night the board was empty after ten. Show that in a test before anybody repairs it.", Proof: "The new test fails at 23:50, all others pass."},
		Plan{Title: "Look at tomorrow as well", Aim: "When nothing is left today, show the first ferry of tomorrow. The layout stays as it is.", Proof: "The test from the last step passes, and the board shows 00:35 at 23:50.", Minutes: 90, Cost: 15000},
		Plan{Title: "Late ferries in bold", Aim: "A ferry that is late should catch the eye. Colour alone is not enough.", Proof: "Look at the board with one late ferry, from ten metres away."},
		Plan{Title: "Large type on small screens", Aim: "Half of the people look at the board on their phone.", Proof: "Open the page at 360 pixels. Nothing is cut off."})
	if p.err != nil {
		return
	}
	p.open("editor", st[0])
	a := p.patch("editor", st[0], "Say where the board stands", "", map[string]string{"main.go": demoMain2})
	p.take("manager", a)
	p.wait(6)
	p.check("manager", st[0], dev, "test", 0, "?   \tharbour\t[no test files]\nok  \tharbour/board\t0.002s", 840)
	p.on("viewer", func(*act) error { return nil })
	p.on("owner", func(x *act) error { return x.review(st[0], "good", "Short and clear.") })
	p.on("manager", func(x *act) error {
		return x.finish(st[0], "The first line names the pier. The name is a constant for now.")
	})
	p.on("manager", func(x *act) error {
		return x.remark(st[0], "decision", "The board shows one ferry, not a list. From ten metres away nobody reads a list.")
	})
	p.clock = platform.Now() - 86400 - 7200
	p.open("editor", st[1])
	a = p.patch("editor", st[1], "Ask for the next ferry at 23:50", "The board needs the whole week for that, so the table has seven days now. The search itself is not repaired yet.", map[string]string{"main.go": demoMain3, "board/next.go": demoNext2, "board/next_test.go": demoTest2})
	p.wait(5)
	p.take("manager", a)
	p.on("editor", func(x *act) error {
		_, err := x.look(st[1], true, "TestNight fails at 23:50, the others pass", "")
		return err
	})
	p.on("owner", func(x *act) error {
		return x.review(st[1], "good", "Good that it fails first.")
	})
	p.on("editor", func(x *act) error {
		return x.finish(st[1], "The fault can be shown in one second now.")
	})
	p.clock = platform.Now() - 5400
	p.open("editor", st[2])
	a = p.patch("editor", st[2], "Search the whole week", "Go through the days one after the other, beginning with today.", map[string]string{"board/next.go": demoNext3, "README.md": demoReadme2})
	p.take("manager", a)
	p.wait(4)
	p.check("manager", st[2], dev, "test", 1, demoFail, 1210)
	var trail, zone, day int64
	p.on("editor", func(x *act) error {
		trail = x.Int("SELECT id FROM trails WHERE step_id=? AND status='open'", st[2])
		_, err := x.clue(trail, "seen", "Only at night. At 14:00 the test for the afternoon passes.", 0, 0, false)
		return err
	})
	p.on("editor", func(x *act) (err error) {
		zone, err = x.clue(trail, "guess", "The clock of the test runs in another time zone.", 0, 0, false)
		return err
	})
	p.on("editor", func(x *act) error {
		k, err := x.clue(trail, "try", "Print the minutes that the test hands over.", zone, 0, false)
		if err != nil {
			return err
		}
		return x.settle(k, "no", "It prints 1430, which is 23:50. The clock is right.")
	})
	p.on("editor", func(x *act) error {
		return x.settle(zone, "out", "The test hands over plain minutes. No time zone is involved.")
	})
	p.on("manager", func(x *act) (err error) {
		if day, err = x.clue(trail, "guess", "The ferries of tomorrow are compared with the time of today.", 0, 0, false); err != nil {
			return err
		}
		k, err := x.clue(trail, "try", "Ask for the next ferry at 23:50 with a ferry at 23:55 tomorrow.", day, 0, false)
		if err != nil {
			return err
		}
		return x.settle(k, "yes", "That one is found, the one at 00:35 is not. So 35 is compared with 1430.")
	})
	p.patch("editor", st[2], "Tomorrow begins at midnight", "From the second day on every ferry counts, whatever the clock says today.", map[string]string{"board/next.go": demoNext4, "board/next_test.go": demoTest4, "README.md": demoReadme4})
	b := p.patch("manager", st[2], "Say in the README that times are local", "", map[string]string{"README.md": demoReadme3})
	p.take("manager", b)
	p.on("manager", func(x *act) error {
		return x.remark(st[2], "note", "The table for Sunday comes from the winter timetable. Ask the harbour office before May.")
	})
	p.on("manager", func(x *act) error {
		for _, f := range []string{"board/next.go", "board/next_test.go"} {
			if err := x.Run("INSERT INTO released(project_id,path,user_id,created_at) VALUES(?,?,?,?)", x.pid(), f, x.uid, x.s.now()); err != nil {
				return err
			}
		}
		return x.log(0, "changed what the model may see", "2 files released. New: board/next.go, board/next_test.go")
	})
	// the time people spent is part of the story, too
	p.on("editor", func(x *act) error {
		if err := x.clock(st[2], false); err != nil {
			return err
		}
		return x.Run("INSERT INTO stints(project_id,step_id,user_id,started_at,seen_at,ended_at) VALUES(?1,?2,?3,?4,?5,?5)", x.pid(), st[2], p.who["manager"], platform.Now()-4800, platform.Now()-3000)
	})
}

func (p *play) paused() {
	p.clock = platform.Now() - 3*86400 - 40000
	p.begin("editor", "Recipe scaler", "Type a recipe for four, get it for eleven. Amounts must be ones a kitchen can measure.", false, map[string]string{"scale.py": demoScale, "test_scale.py": demoScaleTest, "README.md": "# Recipe scaler\n\n    python3 -m pytest\n"})
	st := p.plan("editor", Plan{Title: "Round to what a spoon can hold", Aim: "0.37 of a teaspoon helps nobody.", Proof: "Scale the pancakes from 4 to 11 and read the amounts aloud."}, Plan{Title: "Keep the unit people wrote", Aim: "Whoever writes cups gets cups."})
	if p.err != nil {
		return
	}
	p.open("editor", st[0])
	a := p.patch("editor", st[0], "Round to quarters", "", map[string]string{"scale.py": strings.Replace(demoScale, "    return amount * people / 4\n", "    return round(amount * people / 4 * 4) / 4\n", 1)})
	p.take("editor", a)
	p.on("editor", func(x *act) error {
		if err := x.remark(0, "pause", "Quarters work for spoons, but not for eggs. Next: whole numbers for things one can count."); err != nil {
			return err
		}
		if err := x.Run("UPDATE stints SET ended_at=? WHERE project_id=? AND ended_at IS NULL", x.s.now(), x.pid()); err != nil {
			return err
		}
		return x.Run("UPDATE projects SET status='paused' WHERE id=?", x.pid())
	})
}

func (p *play) private() {
	p.clock = platform.Now() - 4*86400
	p.begin("owner", "Wage letters", "Letters to the staff about their new wages. Not for everybody's eyes before June.", true, map[string]string{"letter.txt": "Dear {{name}},\n\nfrom June your wage is {{wage}} a month.\n"})
	p.plan("owner", Plan{Title: "One letter for each person", Proof: "Print three letters and compare them with the list."})
}

const demoMod = "module harbour\n\ngo 1.22\n"

const demoMain1 = `package main

import (
	"fmt"
	"time"

	"harbour/board"
)

var today = []board.Ferry{{To: "Island", Minutes: 6*60 + 20}, {To: "Island", Minutes: 14*60 + 40}, {To: "Mainland", Minutes: 22 * 60}}

func main() {
	now := time.Now()
	f, ok := board.Next(today, now.Hour()*60+now.Minute())
	if !ok {
		fmt.Println("No ferry")
		return
	}
	fmt.Println(f)
}
`

const demoMain2 = `package main

import (
	"fmt"
	"time"

	"harbour/board"
)

const pier = "Pier 3"

var today = []board.Ferry{{To: "Island", Minutes: 6*60 + 20}, {To: "Island", Minutes: 14*60 + 40}, {To: "Mainland", Minutes: 22 * 60}}

func main() {
	now := time.Now()
	fmt.Println(pier)
	f, ok := board.Next(today, now.Hour()*60+now.Minute())
	if !ok {
		fmt.Println("No ferry")
		return
	}
	fmt.Println(f)
}
`

const demoMain3 = `package main

import (
	"fmt"
	"time"

	"harbour/board"
)

const pier = "Pier 3"

func main() {
	now := time.Now()
	fmt.Println(pier)
	f, ok := board.Next(board.Week, int(now.Weekday()), now.Hour()*60+now.Minute())
	if !ok {
		fmt.Println("No ferry")
		return
	}
	fmt.Println(f)
}
`

const demoNext1 = `// Package board knows when the ferries leave.
package board

import "fmt"

// Ferry is one departure. Minutes count from midnight.
type Ferry struct {
	To      string
	Minutes int
}

func (f Ferry) String() string { return fmt.Sprintf("%02d:%02d %s", f.Minutes/60, f.Minutes%60, f.To) }

// Next finds the first ferry after a time of day.
func Next(today []Ferry, now int) (Ferry, bool) {
	for _, f := range today {
		if f.Minutes > now {
			return f, true
		}
	}
	return Ferry{}, false
}
`

const demoNext2 = `// Package board knows when the ferries leave.
package board

import "fmt"

// Ferry is one departure. Minutes count from midnight.
type Ferry struct {
	To      string
	Minutes int
}

func (f Ferry) String() string { return fmt.Sprintf("%02d:%02d %s", f.Minutes/60, f.Minutes%60, f.To) }

// Table holds the ferries of a week. It begins with Sunday.
type Table [7][]Ferry

var workday = []Ferry{{"Mainland", 35}, {"Island", 380}, {"Island", 880}, {"Mainland", 1320}}

// Week is the timetable of the harbour office.
var Week = Table{{{"Island", 560}, {"Mainland", 1080}}, workday, workday, workday, workday, workday, {{"Mainland", 35}, {"Island", 560}}}

// Next finds the first ferry after a time of day.
func Next(week Table, day, now int) (Ferry, bool) {
	for _, f := range week[day] {
		if f.Minutes > now {
			return f, true
		}
	}
	return Ferry{}, false
}
`

var demoNext3 = strings.Replace(demoNext2, `	for _, f := range week[day] {
		if f.Minutes > now {
			return f, true
		}
	}
`, `	for i := range week {
		for _, f := range week[(day+i)%7] {
			if f.Minutes > now {
				return f, true
			}
		}
	}
`, 1)

var demoNext4 = strings.Replace(demoNext3, `				return f, true
			}
		}
	}
`, `				return f, true
			}
		}
		now = -1 // from tomorrow on, every ferry of the day counts
	}
`, 1)

const demoTest1 = `package board

import "testing"

func TestAfternoon(t *testing.T) {
	f, ok := Next([]Ferry{{"Island", 380}, {"Island", 880}}, 14*60)
	if !ok || f.String() != "14:40 Island" {
		t.Errorf("got %v, want 14:40 Island", f)
	}
}
`

const demoTest2 = `package board

import "testing"

const tuesday = 2

func TestAfternoon(t *testing.T) {
	f, ok := Next(Week, tuesday, 14*60)
	if !ok || f.String() != "14:40 Island" {
		t.Errorf("got %v, want 14:40 Island", f)
	}
}

func TestNight(t *testing.T) {
	f, ok := Next(Week, tuesday, 23*60+50)
	if !ok {
		t.Fatal("got nothing, want 00:35 Mainland")
	}
	if f.String() != "00:35 Mainland" {
		t.Errorf("got %v, want 00:35 Mainland", f)
	}
}
`

const demoTest4 = demoTest2 + `
func TestSundayNight(t *testing.T) {
	if f, ok := Next(Week, 0, 23*60); !ok || f.String() != "00:35 Mainland" {
		t.Errorf("got %v, want 00:35 Mainland", f)
	}
}
`

const demoReadme1 = "# Harbour board\n\nShows the next ferry.\n\n    go run .\n\n## Times\n\nThe board knows the ferries of today.\n"

const demoReadme2 = "# Harbour board\n\nShows the next ferry.\n\n    go run .\n\n## Times\n\nThe board knows the ferries of a week.\n"

const demoReadme3 = "# Harbour board\n\nShows the next ferry.\n\n    go run .\n\n## Times\n\nThe board knows the ferries of a week. All times are local, also in the night when the clocks change.\n"

const demoReadme4 = "# Harbour board\n\nShows the next ferry.\n\n    go run .\n\n## Times\n\nThe board knows the ferries of a week and also looks beyond midnight.\n"

const demoFail = `?   	harbour	[no test files]
--- FAIL: TestNight (0.00s)
    next_test.go:17: got nothing, want 00:35 Mainland
FAIL
FAIL	harbour/board	0.002s
FAIL`

const demoHTML = `<!doctype html>
<title>Next ferry</title>
<main>
  <h1 id="pier">Pier 3</h1>
  <p id="next">14:40 Island</p>
</main>
`

const demoScale = `def scale(amount, people):
    """An amount for four people, for another number of people."""
    return amount * people / 4
`

const demoScaleTest = `from scale import scale


def test_more_people():
    assert scale(2, 8) == 4
`
