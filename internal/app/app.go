// Package app is Cairn: a logbook and co-pilot for building software in small, checked steps.
package app

import (
	"bytes"
	"compress/flate"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"strings"
	"time"

	"github.com/imranbru99/gpt-pilot-alternative-source-code/internal/agent"
	"github.com/imranbru99/gpt-pilot-alternative-source-code/internal/platform"
	"github.com/imranbru99/gpt-pilot-alternative-source-code/internal/source"
)

type (
	// Row is a database record.
	Row = platform.Row
	ctx = platform.Ctx
)

func userErr(s string) error { return platform.UserError(s) }

func asUser(err error) bool { var u platform.UserError; return errors.As(err, &u) }

const schema = `
CREATE TABLE IF NOT EXISTS projects(id INTEGER PRIMARY KEY, workspace_id INTEGER NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE, user_id INTEGER NOT NULL, title TEXT NOT NULL, aim TEXT NOT NULL DEFAULT '', leave TEXT NOT NULL DEFAULT '',
 status TEXT NOT NULL DEFAULT 'active', private INTEGER NOT NULL DEFAULT 0, need_review INTEGER NOT NULL DEFAULT 0, need_run INTEGER NOT NULL DEFAULT 0, most_lines INTEGER NOT NULL DEFAULT 300, rate INTEGER NOT NULL DEFAULT 0,
 use_model INTEGER NOT NULL DEFAULT 1, price INTEGER NOT NULL DEFAULT 300, max_requests INTEGER NOT NULL DEFAULT 60, used_requests INTEGER NOT NULL DEFAULT 0, max_cost INTEGER NOT NULL DEFAULT 0, spent INTEGER NOT NULL DEFAULT 0,
 head INTEGER NOT NULL DEFAULT 0, touched_at INTEGER NOT NULL, created_at INTEGER NOT NULL);
CREATE INDEX IF NOT EXISTS projects_ws ON projects(workspace_id,status);
CREATE TABLE IF NOT EXISTS people(project_id INTEGER NOT NULL REFERENCES projects(id) ON DELETE CASCADE, user_id INTEGER NOT NULL, PRIMARY KEY(project_id,user_id)) WITHOUT ROWID;
CREATE TABLE IF NOT EXISTS blobs(project_id INTEGER NOT NULL REFERENCES projects(id) ON DELETE CASCADE, hash TEXT NOT NULL, data BLOB NOT NULL, size INTEGER NOT NULL, PRIMARY KEY(project_id,hash));
CREATE TABLE IF NOT EXISTS states(id INTEGER PRIMARY KEY, project_id INTEGER NOT NULL REFERENCES projects(id) ON DELETE CASCADE, n INTEGER NOT NULL, parent INTEGER NOT NULL DEFAULT 0, step_id INTEGER NOT NULL DEFAULT 0, user_id INTEGER NOT NULL DEFAULT 0,
 kind TEXT NOT NULL, label TEXT NOT NULL, hash TEXT NOT NULL, tree BLOB NOT NULL, files INTEGER NOT NULL, size INTEGER NOT NULL, created_at INTEGER NOT NULL, UNIQUE(project_id,n));
CREATE TABLE IF NOT EXISTS steps(id INTEGER PRIMARY KEY, project_id INTEGER NOT NULL REFERENCES projects(id) ON DELETE CASCADE, n INTEGER NOT NULL, pos INTEGER NOT NULL, user_id INTEGER NOT NULL DEFAULT 0, title TEXT NOT NULL, aim TEXT NOT NULL DEFAULT '', proof TEXT NOT NULL DEFAULT '',
 status TEXT NOT NULL DEFAULT 'planned', by_model INTEGER NOT NULL DEFAULT 0, base INTEGER NOT NULL DEFAULT 0, done_state INTEGER NOT NULL DEFAULT 0, max_minutes INTEGER NOT NULL DEFAULT 0, max_cost INTEGER NOT NULL DEFAULT 0, spent INTEGER NOT NULL DEFAULT 0, warned INTEGER NOT NULL DEFAULT 0,
 wants_review INTEGER NOT NULL DEFAULT 0, outcome TEXT NOT NULL DEFAULT '', opened_at INTEGER, ended_at INTEGER, created_at INTEGER NOT NULL, UNIQUE(project_id,n));
CREATE UNIQUE INDEX IF NOT EXISTS steps_open ON steps(project_id) WHERE status='open';
CREATE TABLE IF NOT EXISTS patches(id INTEGER PRIMARY KEY, project_id INTEGER NOT NULL REFERENCES projects(id) ON DELETE CASCADE, step_id INTEGER NOT NULL, user_id INTEGER NOT NULL DEFAULT 0, by_model INTEGER NOT NULL DEFAULT 0, title TEXT NOT NULL, why TEXT NOT NULL DEFAULT '', print TEXT NOT NULL, base INTEGER NOT NULL, created_at INTEGER NOT NULL);
CREATE INDEX IF NOT EXISTS patches_step ON patches(step_id);
CREATE TABLE IF NOT EXISTS parts(id INTEGER PRIMARY KEY, project_id INTEGER NOT NULL REFERENCES projects(id) ON DELETE CASCADE, patch_id INTEGER NOT NULL REFERENCES patches(id) ON DELETE CASCADE, n INTEGER NOT NULL, op TEXT NOT NULL, old TEXT NOT NULL, new TEXT NOT NULL, body TEXT NOT NULL,
 status TEXT NOT NULL DEFAULT 'waiting', state_id INTEGER NOT NULL DEFAULT 0, user_id INTEGER NOT NULL DEFAULT 0, say TEXT NOT NULL DEFAULT '', decided_at INTEGER);
CREATE INDEX IF NOT EXISTS parts_patch ON parts(patch_id,n);
CREATE TABLE IF NOT EXISTS companions(id INTEGER PRIMARY KEY, workspace_id INTEGER NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE, project_id INTEGER NOT NULL REFERENCES projects(id) ON DELETE CASCADE, user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE, name TEXT NOT NULL, key TEXT NOT NULL UNIQUE, checks TEXT NOT NULL DEFAULT '[]', version TEXT NOT NULL DEFAULT '', seen_at INTEGER NOT NULL DEFAULT 0, revoked_at INTEGER, created_at INTEGER NOT NULL);
CREATE TABLE IF NOT EXISTS checks(id INTEGER PRIMARY KEY, project_id INTEGER NOT NULL REFERENCES projects(id) ON DELETE CASCADE, step_id INTEGER NOT NULL, companion_id INTEGER NOT NULL DEFAULT 0, user_id INTEGER NOT NULL, kind TEXT NOT NULL, name TEXT NOT NULL, command TEXT NOT NULL DEFAULT '',
 status TEXT NOT NULL, state_id INTEGER NOT NULL DEFAULT 0, hash TEXT NOT NULL DEFAULT '', ran_on TEXT NOT NULL DEFAULT '', ticket TEXT NOT NULL DEFAULT '', print TEXT NOT NULL DEFAULT '', code INTEGER, output TEXT NOT NULL DEFAULT '', hidden INTEGER NOT NULL DEFAULT 0, millis INTEGER NOT NULL DEFAULT 0, reading TEXT NOT NULL DEFAULT '', say TEXT NOT NULL DEFAULT '',
 trail_id INTEGER NOT NULL DEFAULT 0, created_at INTEGER NOT NULL, started_at INTEGER, ended_at INTEGER);
CREATE INDEX IF NOT EXISTS checks_step ON checks(step_id);
CREATE UNIQUE INDEX IF NOT EXISTS checks_live ON checks(companion_id) WHERE kind='run' AND status IN ('waiting','running');
CREATE TABLE IF NOT EXISTS trails(id INTEGER PRIMARY KEY, project_id INTEGER NOT NULL REFERENCES projects(id) ON DELETE CASCADE, step_id INTEGER NOT NULL, user_id INTEGER NOT NULL, title TEXT NOT NULL, status TEXT NOT NULL DEFAULT 'open', cause TEXT NOT NULL DEFAULT '', repair TEXT NOT NULL DEFAULT '', created_at INTEGER NOT NULL, ended_at INTEGER);
CREATE TABLE IF NOT EXISTS clues(id INTEGER PRIMARY KEY, project_id INTEGER NOT NULL REFERENCES projects(id) ON DELETE CASCADE, trail_id INTEGER NOT NULL REFERENCES trails(id) ON DELETE CASCADE, parent INTEGER NOT NULL DEFAULT 0, kind TEXT NOT NULL, user_id INTEGER NOT NULL, by_model INTEGER NOT NULL DEFAULT 0, text TEXT NOT NULL, print TEXT NOT NULL, status TEXT NOT NULL DEFAULT 'open', result TEXT NOT NULL DEFAULT '', check_id INTEGER NOT NULL DEFAULT 0, created_at INTEGER NOT NULL, ended_at INTEGER);
CREATE UNIQUE INDEX IF NOT EXISTS clues_once ON clues(trail_id,kind,print);
CREATE TABLE IF NOT EXISTS remarks(id INTEGER PRIMARY KEY, project_id INTEGER NOT NULL REFERENCES projects(id) ON DELETE CASCADE, step_id INTEGER NOT NULL DEFAULT 0, user_id INTEGER NOT NULL, kind TEXT NOT NULL, text TEXT NOT NULL, created_at INTEGER NOT NULL);
CREATE TABLE IF NOT EXISTS reviews(id INTEGER PRIMARY KEY, project_id INTEGER NOT NULL REFERENCES projects(id) ON DELETE CASCADE, step_id INTEGER NOT NULL, user_id INTEGER NOT NULL, state_id INTEGER NOT NULL, hash TEXT NOT NULL, verdict TEXT NOT NULL, text TEXT NOT NULL, created_at INTEGER NOT NULL);
CREATE TABLE IF NOT EXISTS stints(id INTEGER PRIMARY KEY, project_id INTEGER NOT NULL REFERENCES projects(id) ON DELETE CASCADE, step_id INTEGER NOT NULL, user_id INTEGER NOT NULL, started_at INTEGER NOT NULL, seen_at INTEGER NOT NULL, ended_at INTEGER);
CREATE UNIQUE INDEX IF NOT EXISTS stints_live ON stints(user_id) WHERE ended_at IS NULL;
CREATE TABLE IF NOT EXISTS story(id INTEGER PRIMARY KEY, project_id INTEGER NOT NULL REFERENCES projects(id) ON DELETE CASCADE, step_id INTEGER NOT NULL DEFAULT 0, user_id INTEGER NOT NULL DEFAULT 0, what TEXT NOT NULL, text TEXT NOT NULL DEFAULT '', created_at INTEGER NOT NULL);
CREATE INDEX IF NOT EXISTS story_project ON story(project_id,id);
CREATE TABLE IF NOT EXISTS visits(project_id INTEGER NOT NULL REFERENCES projects(id) ON DELETE CASCADE, user_id INTEGER NOT NULL, story_id INTEGER NOT NULL, at INTEGER NOT NULL, PRIMARY KEY(project_id,user_id)) WITHOUT ROWID;
CREATE TABLE IF NOT EXISTS released(project_id INTEGER NOT NULL REFERENCES projects(id) ON DELETE CASCADE, path TEXT NOT NULL, user_id INTEGER NOT NULL, created_at INTEGER NOT NULL, PRIMARY KEY(project_id,path)) WITHOUT ROWID;
CREATE TABLE IF NOT EXISTS jobs(id INTEGER PRIMARY KEY, workspace_id INTEGER NOT NULL, project_id INTEGER NOT NULL REFERENCES projects(id) ON DELETE CASCADE, step_id INTEGER NOT NULL DEFAULT 0, trail_id INTEGER NOT NULL DEFAULT 0, user_id INTEGER NOT NULL, kind TEXT NOT NULL, wish TEXT NOT NULL DEFAULT '', status TEXT NOT NULL DEFAULT 'waiting', say TEXT NOT NULL DEFAULT '',
 sent TEXT NOT NULL DEFAULT '[]', held TEXT NOT NULL DEFAULT '[]', doc TEXT NOT NULL DEFAULT '', tokens INTEGER NOT NULL DEFAULT 0, cost INTEGER NOT NULL DEFAULT 0, guessed INTEGER NOT NULL DEFAULT 0, result TEXT NOT NULL DEFAULT '', patch_id INTEGER NOT NULL DEFAULT 0, created_at INTEGER NOT NULL, started_at INTEGER, ended_at INTEGER);
CREATE UNIQUE INDEX IF NOT EXISTS jobs_live ON jobs(project_id) WHERE status IN ('waiting','running');
`

type service struct {
	a     *platform.App
	bg    context.Context
	wake  chan struct{}
	now   func() int64
	every time.Duration // the pause between two looks at the list of requests
	wait  time.Duration // how long a companion may wait for a check
}

func newService(bg context.Context, a *platform.App) *service {
	return &service{a: a, bg: bg, wake: make(chan struct{}, 1), now: platform.Now, every: 2 * time.Second, wait: 20 * time.Second}
}

func (s *service) nudge() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// Setup adds the tables, pages and background work of the application.
func Setup(bg context.Context, a *platform.App) error {
	s := newService(bg, a)
	if err := s.prepare(); err != nil {
		return err
	}
	s.start()
	return nil
}

func (s *service) prepare() error {
	if _, err := s.a.DB.Exec(schema); err != nil {
		return err
	}
	if err := s.modules(); err != nil {
		return err
	}
	s.projectRoutes()
	s.stepRoutes()
	s.trailRoutes()
	s.companionRoutes()
	s.modelRoutes()
	s.exportRoutes()
	s.apiRoutes()
	s.a.Dashboard = s.mine
	s.a.Starter = s.starter
	return s.recover()
}

// reader is what pages and changes have in common.
type reader interface {
	All(q string, args ...any) ([]Row, error)
	One(q string, args ...any) (Row, error)
	Int(q string, args ...any) int64
}

// store is a transaction with the comfort of the database type.
type store struct{ tx *sql.Tx }

func (s store) All(q string, args ...any) ([]Row, error) {
	rows, err := s.tx.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	cols, err := rows.Columns()
	if err != nil {
		return nil, err
	}
	out := []Row{}
	for rows.Next() {
		vals, ptrs := make([]any, len(cols)), make([]any, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			return nil, err
		}
		r := Row{}
		for i, c := range cols {
			if b, ok := vals[i].([]byte); ok {
				r[c] = string(b)
			} else {
				r[c] = vals[i]
			}
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s store) One(q string, args ...any) (Row, error) {
	rs, err := s.All(q, args...)
	if err != nil || len(rs) == 0 {
		return nil, err
	}
	return rs[0], nil
}

func (s store) Int(q string, args ...any) int64 {
	var n sql.NullInt64
	if err := s.tx.QueryRow(q, args...).Scan(&n); err != nil && !errors.Is(err, sql.ErrNoRows) {
		slog.Error("number not read", "err", err)
	}
	return n.Int64
}

func (s store) Run(q string, args ...any) error { _, err := s.tx.Exec(q, args...); return err }

func (s store) Changed(q string, args ...any) (int64, error) {
	r, err := s.tx.Exec(q, args...)
	if err != nil {
		return 0, err
	}
	return r.RowsAffected()
}

func (s store) Insert(table string, r Row) (int64, error) {
	cols, marks, args := []string{}, []string{}, []any{}
	for k, v := range r {
		cols, marks, args = append(cols, k), append(marks, "?"), append(args, v)
	}
	res, err := s.tx.Exec("INSERT INTO "+table+"("+strings.Join(cols, ",")+") VALUES("+strings.Join(marks, ",")+")", args...)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// visible is the condition for projects p that a person may see. It takes the person twice.
const visible = "(p.private=0 OR p.user_id=? OR EXISTS(SELECT 1 FROM people x WHERE x.project_id=p.id AND x.user_id=?))"

// projectOf finds a project the person may see: in their workspace and, if it is private, only with a seat in it.
func projectOf(db reader, c *ctx, id int64) (Row, error) {
	p, err := db.One("SELECT p.* FROM projects p WHERE p.id=? AND p.workspace_id=? AND (? OR "+visible+")", id, c.WSID(), c.Role == "owner", c.UID(), c.UID())
	if err == nil && p == nil {
		err = platform.ErrNotFound
	}
	return p, err
}

// inProject reports whether a person can still work in a project: an active member who is not only a viewer.
func inProject(db reader, p Row, uid int64) bool {
	return db.Int("SELECT COUNT(*) FROM members m JOIN users u ON u.id=m.user_id JOIN workspaces w ON w.id=m.workspace_id JOIN projects p ON p.workspace_id=w.id WHERE p.id=? AND m.user_id=? AND m.role<>'viewer' AND u.status='active' AND (m.role='owner' OR "+visible+")", p.I("id"), uid, uid, uid) > 0
}

// leads reports whether this person decides about rules, ceilings, people and the end of a project.
func leads(c *ctx, p Row) bool {
	return c.Can("manager") || c.Can("editor") && p.I("user_id") == c.UID()
}

// act is one change of a project: everything in it happens or nothing.
type act struct {
	store
	s     *service
	p     Row
	uid   int64
	after []func()
	tree  source.Tree // the files as they are now, read when first needed
}

// later runs fn once the change is stored.
func (x *act) later(fn func()) { x.after = append(x.after, fn) }

func (x *act) pid() int64 { return x.p.I("id") }

// log writes one line of the logbook.
func (x *act) log(step int64, what, text string) error {
	_, err := x.Insert("story", Row{"project_id": x.pid(), "step_id": step, "user_id": x.uid, "what": what, "text": clean(text, 2000), "created_at": x.s.now()})
	return err
}

// notify tells a person something once the change is stored, unless it was their own doing or they cannot see it.
func (x *act) notify(uid int64, title, href string) {
	if uid > 0 && uid != x.uid && inProject(x, x.p, uid) {
		x.later(func() { x.s.a.Notify(uid, title, href) })
	}
}

const (
	isClosed = platform.UserError("This project is closed. It can be read, not changed. The lead can open it again.")
	isPaused = platform.UserError("This project is paused. Resume it first.")
)

// change is the only way to alter a project. load finds it inside the transaction.
func (s *service) change(uid int64, load func(store) (Row, error), fn func(*act) error) error {
	t, err := s.a.DB.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = t.Rollback() }()
	x := &act{store: store{t}, s: s, uid: uid}
	if x.p, err = load(x.store); err != nil {
		return err
	}
	if err := fn(x); err != nil {
		return err
	}
	if err := x.Run("UPDATE projects SET touched_at=? WHERE id=?", s.now(), x.pid()); err != nil {
		return err
	}
	if uid > 0 {
		if err := x.Run("UPDATE stints SET seen_at=? WHERE project_id=? AND user_id=? AND ended_at IS NULL", s.now(), x.pid(), uid); err != nil {
			return err
		}
	}
	if err := t.Commit(); err != nil {
		return err
	}
	for _, f := range x.after {
		f()
	}
	s.a.Hub.Publish(fmt.Sprintf("ws:%d", x.p.I("workspace_id")), "project", Row{"id": x.pid()})
	s.nudge()
	return nil
}

// do changes a project on behalf of a person.
func (s *service) do(c *ctx, project int64, fn func(*act) error) error {
	return s.change(c.UID(), func(db store) (Row, error) { return projectOf(db, c, project) }, fn)
}

func (x *act) running() error {
	switch x.p.S("status") {
	case "closed":
		return isClosed
	case "paused":
		return isPaused
	}
	return nil
}

// write is do for a project that is not closed or paused.
func (s *service) write(c *ctx, project int64, fn func(*act) error) error {
	return s.do(c, project, func(x *act) error {
		if err := x.running(); err != nil {
			return err
		}
		return fn(x)
	})
}

// own changes a project on behalf of the program itself, or of a person who was checked before.
func (s *service) own(uid, project int64, fn func(*act) error) error {
	return s.change(uid, func(db store) (Row, error) {
		p, err := db.One("SELECT * FROM projects WHERE id=?", project)
		if err == nil && p == nil {
			err = platform.ErrNotFound
		}
		return p, err
	}, fn)
}

// parentOf finds the project of a step, patch, trail and so on. Whether the person may see it is checked afterwards.
func (s *service) parentOf(table string, id int64) int64 {
	return s.a.DB.Int("SELECT project_id FROM "+table+" WHERE id=?", id)
}

func (s *service) names(ws int64) map[int64]string {
	us, _ := s.a.DB.All("SELECT id,name FROM users WHERE id IN (SELECT user_id FROM members WHERE workspace_id=?1) OR id IN (SELECT p.user_id FROM projects p WHERE p.workspace_id=?1) OR id IN (SELECT e.user_id FROM story e JOIN projects p ON p.id=e.project_id WHERE p.workspace_id=?1)", ws)
	m := map[int64]string{}
	for _, u := range us {
		m[u.I("id")] = u.S("name")
	}
	return m
}

func (s *service) model(ws int64) agent.Model {
	t := .2
	w, _ := s.a.DB.One("SELECT * FROM workspaces WHERE id=?", ws)
	if w.S("llm_base") != "" && w.S("llm_model") != "" {
		return agent.Model{Base: w.S("llm_base"), Name: w.S("llm_model"), Key: s.a.Open(w.S("llm_key")), AllowPrivate: s.a.Cfg.AllowPrivateNet, Temperature: &t, MaxTokens: mostTokens}
	}
	return agent.Model{Base: s.a.Cfg.LLMBase, Name: s.a.Cfg.LLMModel, Key: s.a.Cfg.LLMKey, AllowPrivate: true, Temperature: &t, MaxTokens: mostTokens}
}

// packTree and openTree store the list of files of a state in a small form.
func packTree(t source.Tree) ([]byte, error) {
	j, err := json.Marshal(t)
	if err != nil {
		return nil, err
	}
	var b bytes.Buffer
	w, _ := flate.NewWriter(&b, flate.BestSpeed)
	if _, err := w.Write(j); err != nil {
		return nil, err
	}
	err = w.Close()
	return b.Bytes(), err
}

func openTree(s string) (source.Tree, error) {
	j, err := io.ReadAll(flate.NewReader(strings.NewReader(s)))
	if err != nil {
		return nil, err
	}
	t := source.Tree{}
	return t, json.Unmarshal(j, &t)
}

func treeOf(db reader, project, state int64) (source.Tree, Row, error) {
	if state == 0 {
		return source.Tree{}, Row{}, nil
	}
	r, err := db.One("SELECT * FROM states WHERE id=? AND project_id=?", state, project)
	if err != nil {
		return nil, nil, err
	}
	if r == nil {
		return nil, nil, platform.ErrNotFound
	}
	t, err := openTree(r.S("tree"))
	delete(r, "tree")
	return t, r, err
}

func blobOf(db reader, project int64, hash string) (string, error) {
	r, err := db.One("SELECT data FROM blobs WHERE project_id=? AND hash=?", project, hash)
	if err != nil {
		return "", err
	}
	if r == nil {
		return "", errors.New("a stored file is missing")
	}
	return r.S("data"), nil
}

// files returns the present files of the project.
func (x *act) files() (source.Tree, error) {
	if x.tree == nil {
		t, _, err := treeOf(x, x.pid(), x.p.I("head"))
		if err != nil {
			return nil, err
		}
		x.tree = t
	}
	return x.tree, nil
}

func (x *act) keep(data string) (source.Entry, error) {
	h := source.Sum(data)
	return source.Entry{Hash: h, Size: int64(len(data))}, x.Run("INSERT OR IGNORE INTO blobs(project_id,hash,data,size) VALUES(?,?,?,?)", x.pid(), h, []byte(data), len(data))
}

// setState stores a new state of the files and makes it the present one. Nothing is ever overwritten, so every state
// that was reached once can be reached again.
func (x *act) setState(t source.Tree, kind, label string, parent, step int64) (int64, bool, error) {
	if h := t.Hash(); x.p.I("head") > 0 && x.Int("SELECT COUNT(*) FROM states WHERE id=? AND hash=?", x.p.I("head"), h) > 0 {
		return x.p.I("head"), false, nil
	}
	total := int64(0)
	for _, e := range t {
		total += e.Size
	}
	if len(t) > source.MostFiles || total > source.MostTotal {
		return 0, false, userErr(fmt.Sprintf("A project holds up to %d files and %d MB.", source.MostFiles, source.MostTotal>>20))
	}
	if err := source.CheckNames(t.Names()); err != nil {
		return 0, false, userErr("This is not possible: " + err.Error() + ".")
	}
	b, err := packTree(t)
	if err != nil {
		return 0, false, err
	}
	id, err := x.Insert("states", Row{"project_id": x.pid(), "n": 1 + x.Int("SELECT MAX(n) FROM states WHERE project_id=?", x.pid()), "parent": parent, "step_id": step, "user_id": x.uid, "kind": kind, "label": line(label, 200), "hash": t.Hash(), "tree": b, "files": len(t), "size": total, "created_at": x.s.now()})
	if err != nil {
		return 0, false, err
	}
	if err := x.Run("UPDATE projects SET head=? WHERE id=?", id, x.pid()); err != nil {
		return 0, false, err
	}
	x.p["head"], x.tree = id, maps.Clone(t)
	return id, true, nil
}

// tick closes clocks nobody stopped, gives up on checks without an answer and finds a new lead when one has left.
func (s *service) tick(context.Context) {
	db := s.a.DB
	now := s.now()
	gone := "NOT EXISTS(SELECT 1 FROM members m JOIN users u ON u.id=m.user_id WHERE m.workspace_id=p.workspace_id AND m.user_id=p.user_id AND m.role<>'viewer' AND u.status='active')"
	ps, err := db.All("SELECT p.id FROM projects p WHERE EXISTS(SELECT 1 FROM stints t WHERE t.project_id=p.id AND t.ended_at IS NULL AND t.seen_at<?) OR EXISTS(SELECT 1 FROM checks k WHERE k.project_id=p.id AND (k.status='running' AND k.started_at<? OR k.status='waiting' AND k.created_at<?)) OR p.status<>'closed' AND "+gone+" LIMIT 300", now-idle, now-longest, now-86400)
	if err != nil {
		slog.Error("round not made", "err", err)
		return
	}
	for _, p := range ps {
		if err := s.own(0, p.I("id"), (*act).tidy); err != nil {
			slog.Error("project not tidied", "project", p.I("id"), "err", err)
		}
	}
}

const (
	idle    = 45 * 60 // seconds without any action after which a clock stops
	longest = 2 * 3600
)

func (x *act) tidy() error {
	now := x.s.now()
	if err := x.Run("UPDATE stints SET ended_at=seen_at WHERE project_id=? AND ended_at IS NULL AND seen_at<?", x.pid(), now-idle); err != nil {
		return err
	}
	ks, err := x.All("SELECT * FROM checks WHERE project_id=? AND (status='running' AND started_at<? OR status='waiting' AND created_at<?)", x.pid(), now-longest, now-86400)
	if err != nil {
		return err
	}
	for _, k := range ks {
		st, say := "lost", "No answer came within two hours. It is not known whether the command ran to its end. It is not started again by itself."
		if k.S("status") == "waiting" {
			st, say = "withdrawn", "Nobody took it within a day."
		}
		if err := x.Run("UPDATE checks SET status=?,say=?,ended_at=? WHERE id=?", st, say, now, k.I("id")); err != nil {
			return err
		}
		x.notify(k.I("user_id"), "The check “"+short(k.S("name"))+"” got no answer", stepHref(k.I("step_id")))
	}
	if x.p.S("status") == "closed" || x.Int("SELECT COUNT(*) FROM members m JOIN users u ON u.id=m.user_id WHERE m.workspace_id=? AND m.user_id=? AND m.role<>'viewer' AND u.status='active'", x.p.I("workspace_id"), x.p.I("user_id")) > 0 {
		return nil
	}
	o := x.Int("SELECT m.user_id FROM members m JOIN users u ON u.id=m.user_id AND u.status='active' WHERE m.workspace_id=? AND m.role='owner' ORDER BY m.rowid LIMIT 1", x.p.I("workspace_id"))
	if o == 0 {
		return nil
	}
	if err := x.Run("UPDATE projects SET user_id=? WHERE id=?", o, x.pid()); err != nil {
		return err
	}
	x.p["user_id"] = o
	x.notify(o, "You now lead “"+short(x.p.S("title"))+"”", projectHref(x.pid()))
	return x.log(0, "the lead changed", "The person who led this project can no longer do so. The owner of the workspace takes over.")
}

func projectHref(id int64) string { return fmt.Sprintf("/app/projects/%d", id) }
func stepHref(id int64) string    { return fmt.Sprintf("/app/steps/%d", id) }
func trailHref(id int64) string   { return fmt.Sprintf("/app/trails/%d", id) }
