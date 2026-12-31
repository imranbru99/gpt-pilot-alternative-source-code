// Package wire is what server and companion say to each other. The server can ask for a check by its name. There is
// no field for a command or an argument, in either direction, that a companion would run.
package wire

import (
	"regexp"

	"github.com/imranbru99/gpt-pilot-alternative-source-code/internal/source"
)

// Version of the companion.
const Version = "1.0"

var name = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,39}$`)

// CheckName reports whether a text can be the name of a check.
func CheckName(s string) bool { return name.MatchString(s) }

type (
	// Check is a command a developer has allowed. The command is sent to be shown, not to be run.
	Check struct {
		Name    string `json:"name"`
		Command string `json:"command"`
	}
	// Hello is the first word of a companion.
	Hello struct {
		Version string  `json:"version"`
		Checks  []Check `json:"checks"`
	}
	// Head is the present state of a project.
	Head struct {
		N    int64  `json:"n"`
		Hash string `json:"hash"`
	}
	// Welcome is the answer to Hello.
	Welcome struct {
		Project string   `json:"project"`
		Status  string   `json:"status"`
		Step    string   `json:"step"`
		Head    Head     `json:"head"`
		Leave   []string `json:"leave"`
		Address string   `json:"address"`
	}
	// State is a state with its files.
	State struct {
		Head  Head        `json:"head"`
		Files source.Tree `json:"files"`
	}
	// Send makes the files of a computer the present state.
	Send struct {
		Base  string      `json:"base"`
		Files source.Tree `json:"files"`
		Label string      `json:"label"`
	}
	// Sent is the answer to Send.
	Sent struct {
		Head  Head `json:"head"`
		Fresh bool `json:"fresh"`
	}
	// Proposal is a patch for the open step.
	Proposal struct {
		Title string `json:"title"`
		Why   string `json:"why"`
		Patch string `json:"patch"`
	}
	// Proposed is the answer to Proposal.
	Proposed struct {
		Address string `json:"address"`
		Note    string `json:"note"`
	}
	// Ask is a check somebody wants to see.
	Ask struct {
		ID   int64  `json:"id"`
		Name string `json:"name"`
		Step string `json:"step"`
		By   string `json:"by"`
		Head Head   `json:"head"`
	}
	// Next is the answer to the question for work.
	Next struct {
		Check *Ask `json:"check"`
	}
	// Take is sent after the yes, with the state of the files on that computer.
	Take struct {
		Hash string `json:"hash"`
	}
	// Taken holds the ticket without which no result is accepted.
	Taken struct {
		Ticket string `json:"ticket"`
	}
	// No is the refusal of a check.
	No struct {
		Why string `json:"why"`
	}
	// Result is what a check gave.
	Result struct {
		Ticket   string `json:"ticket"`
		Code     int64  `json:"code"`
		Output   string `json:"output"`
		Millis   int64  `json:"millis"`
		Hidden   int64  `json:"hidden"`
		TimedOut bool   `json:"timed_out"`
	}
	// Stored is the answer to Result.
	Stored struct {
		Already bool `json:"already"`
	}
)
