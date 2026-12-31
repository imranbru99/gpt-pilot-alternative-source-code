// Command cairn is the companion on the computer of a developer.
package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/imranbru99/gpt-pilot-alternative-source-code/internal/companion"
)

const help = `cairn connects a folder with a project on a Cairn server.

  cairn connect <address>    asks for the key and stores it in .cairn
  cairn status               compares the folder with the project
  cairn send [-m "words"]    makes the files of this folder the present state
  cairn pull                 brings the present state into this folder
  cairn propose "title"      makes a patch out of your changes, for the open step
  cairn watch                waits for checks and asks you before each one

Options, before or after the command:
  -C <folder>      work in another folder
  -m <words>       a few words about what you send, or why you propose it
  --with <file>    send a file although it seems to hold a secret
  --theirs <file>  give up your changes in a file that was changed on both sides
  --mine <file>    keep your version of such a file
  --limit <time>   how long a check may run, 10m if nothing is said
  --plain          allow an address with http:// that is not on this computer
`

type list []string

func (l *list) String() string     { return strings.Join(*l, ",") }
func (l *list) Set(s string) error { *l = append(*l, s); return nil }

func main() {
	if err := run(os.Args[1:]); err != nil {
		if !errors.Is(err, flag.ErrHelp) {
			fmt.Fprintln(os.Stderr, "cairn: "+err.Error())
		}
		os.Exit(1)
	}
}

func run(args []string) error {
	fs := flag.NewFlagSet("cairn", flag.ContinueOnError)
	fs.Usage = func() { fmt.Fprint(os.Stderr, help) }
	var with, theirs, mine list
	dir, words, plain := fs.String("C", ".", ""), fs.String("m", "", ""), fs.Bool("plain", false, "")
	limit := fs.Duration("limit", 0, "")
	fs.Var(&with, "with", "")
	fs.Var(&theirs, "theirs", "")
	fs.Var(&mine, "mine", "")
	rest := []string{}
	for len(args) > 0 { // options may stand on both sides of the command
		if err := fs.Parse(args); err != nil {
			return err
		}
		if args = fs.Args(); len(args) > 0 {
			rest, args = append(rest, args[0]), args[1:]
		}
	}
	if len(rest) == 0 || rest[0] == "help" {
		fs.Usage()
		return nil
	}
	x, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	f, err := companion.Open(*dir)
	if err != nil {
		return err
	}
	defer f.Close()
	if rest[0] == "connect" {
		if len(rest) != 2 {
			return errors.New("which server? cairn connect https://cairn.example.org")
		}
		s, err := companion.CheckServer(rest[1], *plain)
		if err != nil {
			return err
		}
		fmt.Print("Key: ")
		k, err := bufio.NewReader(os.Stdin).ReadString('\n')
		if k = strings.TrimSpace(k); k == "" {
			return fmt.Errorf("no key was entered (%v)", err)
		}
		_, err = companion.Connect(x, f, companion.Link{Server: s, Key: k}, os.Stdout)
		return err
	}
	m, err := companion.Load(f, os.Stdout)
	if err != nil {
		return err
	}
	if *limit > 0 {
		m.Limit = *limit
	}
	switch rest[0] {
	case "status":
		return m.Status(x)
	case "send":
		return m.Send(x, *words, with)
	case "pull":
		return m.Pull(x, theirs, mine)
	case "propose":
		return m.Propose(x, strings.Join(rest[1:], " "), *words)
	case "watch":
		return m.Watch(x, companion.NewAsker(os.Stdin))
	}
	fs.Usage()
	return fmt.Errorf("“%s” is not a command", rest[0])
}
