package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/jesdga95/quecto-harness/internal/config"
	"github.com/jesdga95/quecto-harness/internal/llm"
	"github.com/jesdga95/quecto-harness/internal/perms"
	"github.com/jesdga95/quecto-harness/internal/store"
	"github.com/jesdga95/quecto-harness/internal/tools"
)

// SetScratchRoot names the folder that conversations started without a
// project get their own folders in. It is called once, before the first
// request.
func (e *Engine) SetScratchRoot(root string) { e.scratch = root }

// ScratchRoot is the folder SetScratchRoot named.
func (e *Engine) ScratchRoot() string { return e.scratch }

// CreateScratch starts a conversation in a new folder of its own, for work
// that needs no existing project.
func (e *Engine) CreateScratch() (*Session, error) {
	if e.scratch == "" {
		return nil, errors.New("No folder is set for conversations without a project")
	}
	a, err := e.active()
	if err != nil {
		return nil, err
	}
	dir, err := store.MintScratch(e.scratch, time.Now())
	if err != nil {
		return nil, err
	}
	s := newSession(store.NewID(), dir, a.ID, a.Model, e.cfg.Config().Toolset)
	s.Scratch = true
	e.mu.Lock()
	e.live[s.ID] = s
	e.mu.Unlock()
	e.save(s)
	return s, nil
}

// removeScratch deletes the scratch folder a deleted conversation worked in,
// unless a session record still names it.
func (e *Engine) removeScratch(dir string) {
	if !store.IsScratch(e.scratch, dir) {
		return
	}
	claims, _ := e.store.Claims()
	for _, c := range claims {
		if filepath.Clean(c) == filepath.Clean(dir) {
			return
		}
	}
	if err := os.RemoveAll(dir); err != nil {
		log.Printf("%s: %v: the folder is left behind", dir, err)
	}
}

// Sweep timing: the first pass waits for the harness to settle, and later
// ones run a few times a day.
const (
	sweepFirst = 2 * time.Minute
	sweepEvery = 6 * time.Hour
)

// Sweep removes, now and then, the scratch folders no conversation holds. It
// returns when ctx ends.
func (e *Engine) Sweep(ctx context.Context) {
	if e.scratch == "" {
		return
	}
	wait := sweepFirst
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		wait = sweepEvery
		e.sweepOnce(time.Now())
	}
}

// sweepOnce is one pass. Nothing is removed while a session file cannot be
// read, since that one may hold any folder.
func (e *Engine) sweepOnce(now time.Time) []string {
	claims, ok := e.store.Claims()
	if !ok {
		log.Printf("scratch sweep skipped: a session file could not be read")
		return nil
	}
	for _, s := range e.liveSessions() {
		s.mu.Lock()
		claims = append(claims, s.Project, s.Pending, s.LeftIn)
		s.mu.Unlock()
	}
	since, err := e.sweepSince(now)
	if err != nil {
		log.Printf("scratch sweep skipped: %v", err)
		return nil
	}
	removed := store.Sweep(e.scratch, claims, since, now)
	if len(removed) > 0 {
		log.Printf("scratch sweep removed %d folders", len(removed))
	}
	return removed
}

// sweepSince is when the harness first swept, kept in the state folder. A
// folder dated before it is not one this session store has known about.
func (e *Engine) sweepSince(now time.Time) (time.Time, error) {
	path := filepath.Join(e.cfg.Paths().Home, "scratch-known-since")
	if raw, err := os.ReadFile(path); err == nil {
		return time.Parse(time.RFC3339, strings.TrimSpace(string(raw)))
	} else if !errors.Is(err, os.ErrNotExist) {
		return time.Time{}, err
	}
	if err := config.WriteAtomic(path, []byte(now.UTC().Format(time.RFC3339)+"\n"), 0o600); err != nil {
		return time.Time{}, err
	}
	return now, nil
}

// directoryArgs is what change_directory and request_directory take.
type directoryArgs struct {
	Path string `json:"path"`
}

// folderFor resolves the folder a directory tool names: absolute, existing,
// and not one the harness keeps for itself.
func (e *Engine) folderFor(arg string) (string, error) {
	arg = strings.TrimSpace(arg)
	if !filepath.IsAbs(arg) {
		return "", fmt.Errorf("%s is not an absolute path: pass the folder's full path", arg)
	}
	real, err := config.ResolveProject(arg)
	if err != nil {
		return "", err
	}
	if store.InScratchRoot(e.scratch, real) {
		return "", fmt.Errorf("%s is in the folder the harness keeps for conversations without a project, so it cannot be used", real)
	}
	if home := e.cfg.Paths().Home; store.InScratchRoot(home, real) {
		return "", fmt.Errorf("%s is in the harness state folder, so it cannot be used", real)
	}
	return real, nil
}

// directoryRequest builds the card for a directory tool, or reports that the
// call needs none. A folder that cannot be resolved needs no card: the tool
// answers with why.
func (e *Engine) directoryRequest(s *Session, call llm.ToolCall, mode config.Mode) (perms.Request, bool) {
	var args directoryArgs
	json.Unmarshal([]byte(call.Function.Arguments), &args)
	req := perms.Request{Tool: call.Function.Name, Args: string(call.Function.Arguments)}
	if call.Function.Name == "request_directory" && strings.TrimSpace(args.Path) == "" {
		// The picker is the user's own act, so it is shown in every mode.
		return req, true
	}
	if call.Function.Name == "change_directory" && s.Parent != "" {
		return req, false
	}
	real, err := e.folderFor(args.Path)
	if err != nil || mode == config.ModeFull {
		return req, false
	}
	req.Path = real
	return req, true
}

// changeDirectory grants the folder at once and moves the conversation there
// when the turn ends. approved is the folder the card showed, if any.
func (e *Engine) changeDirectory(s *Session, runner *tools.Runner, call llm.ToolCall, approved string) (tools.Result, error) {
	if s.Parent != "" {
		return tools.Result{}, errors.New("only the conversation that launched you can move to another folder: use request_directory to reach one")
	}
	var args directoryArgs
	if err := json.Unmarshal([]byte(call.Function.Arguments), &args); err != nil {
		return tools.Result{}, fmt.Errorf("read the arguments: %w", err)
	}
	real, err := e.folderFor(args.Path)
	if err != nil {
		return tools.Result{}, err
	}
	if approved != "" && real != approved {
		return tools.Result{}, fmt.Errorf("%s now leads to another folder than the one approved: ask again", args.Path)
	}
	info, err := os.Stat(real)
	if err != nil {
		return tools.Result{}, err
	}
	s.mu.Lock()
	if real == s.Project {
		s.mu.Unlock()
		return tools.Result{Output: "This conversation already works in " + real + "."}, nil
	}
	s.Pending, s.pendingInfo = real, info
	if !slices.Contains(s.Folders, real) {
		s.Folders = append(s.Folders, real)
	}
	runner.Folders = slices.Clone(s.Folders)
	s.mu.Unlock()
	e.save(s)
	return tools.Result{Output: "Access to " + real + " is granted now. This conversation moves there when this turn ends; until then, bash still starts in the current folder, so use absolute paths under the new one. Finish your reply: the move, and any copy of files, happens after it."}, nil
}

// requestDirectory gives the conversation an extra folder: the one named, or
// the one the user picked on the card.
func (e *Engine) requestDirectory(s *Session, runner *tools.Runner, call llm.ToolCall, d perms.Decision) (tools.Result, error) {
	var args directoryArgs
	if err := json.Unmarshal([]byte(call.Function.Arguments), &args); err != nil {
		return tools.Result{}, fmt.Errorf("read the arguments: %w", err)
	}
	arg := strings.TrimSpace(args.Path)
	if arg == "" {
		if d.Path == "" {
			return tools.Result{Output: "The user chose no folder."}, nil
		}
		arg = d.Path
	}
	real, err := e.folderFor(arg)
	if err != nil {
		return tools.Result{}, err
	}
	if args.Path != "" && d.Path != "" && real != d.Path {
		return tools.Result{}, fmt.Errorf("%s now leads to another folder than the one approved: ask again", args.Path)
	}
	s.mu.Lock()
	if real != s.Project && !slices.Contains(s.Folders, real) {
		s.Folders = append(s.Folders, real)
	}
	runner.Folders = slices.Clone(s.Folders)
	s.mu.Unlock()
	e.save(s)
	if args.Path == "" {
		return tools.Result{Output: "The user chose " + real + ". This conversation can reach it now."}, nil
	}
	return tools.Result{Output: "This conversation can reach " + real + " now."}, nil
}

// applyMove moves the conversation to the folder change_directory named, and
// finishes copying a scratch folder's files when a move was cut off before
// that. It runs when a turn ends and again before the next one starts. Each
// step is saved before the page is told, which then reads the session again.
func (e *Engine) applyMove(s *Session) {
	s.mu.Lock()
	pending, info := s.Pending, s.pendingInfo
	s.mu.Unlock()
	changed := false
	if pending != "" {
		e.moveTo(s, pending, info)
		changed = true
	}
	s.mu.Lock()
	from, to, carry := s.LeftIn, s.Project, s.LeftIn != "" && s.Carried == nil
	s.mu.Unlock()
	if carry {
		c := store.CarryScratch(from, to)
		s.mu.Lock()
		s.Carried = &c
		s.appendEntry(store.Entry{Kind: "moved", Role: "system", Visible: true, Meta: movedMeta(to, &c)})
		s.mu.Unlock()
		e.save(s)
		changed = true
	}
	if changed {
		project, _ := s.Where()
		e.publish(s.ID, ev("moved", map[string]any{"project": project}))
	}
}

// moveTo switches the project. The folder has to be the one the user
// approved; one that moved or changed is dropped with a note.
func (e *Engine) moveTo(s *Session, pending string, info os.FileInfo) {
	real, err := config.ResolveProject(pending)
	if err == nil && real != pending {
		err = fmt.Errorf("%s now leads to %s", pending, real)
	}
	if err == nil && info != nil {
		if now, serr := os.Stat(real); serr != nil || !os.SameFile(now, info) {
			err = fmt.Errorf("%s is not the folder that was approved", pending)
		}
	}
	if err == nil && !e.cfg.HasProject(real) {
		_, err = e.cfg.AddProject(real)
	}
	s.mu.Lock()
	defer func() {
		s.mu.Unlock()
		e.save(s)
	}()
	if err != nil {
		s.Pending, s.pendingInfo = "", nil
		s.appendEntry(store.Entry{Kind: "moved", Role: "system", Visible: true,
			Meta: map[string]any{"to": pending, "error": err.Error()}})
		return
	}
	old, scratch := s.Project, s.Scratch
	s.Project, s.Pending, s.pendingInfo = real, "", nil
	s.Folders = slices.DeleteFunc(s.Folders, func(f string) bool { return f == real })
	if scratch {
		// The copy and its note follow, and a restart between the two finds
		// LeftIn without Carried and runs the copy then.
		s.Scratch, s.LeftIn, s.Carried = false, old, nil
		return
	}
	s.appendEntry(store.Entry{Kind: "moved", Role: "system", Visible: true, Meta: map[string]any{"to": real}})
}

// movedMeta is what the transcript shows of a move out of a scratch folder.
func movedMeta(to string, c *store.Carried) map[string]any {
	return map[string]any{
		"to": to, "copied": c.Copied, "there": c.There, "failed": c.Failed,
		"held": c.Held, "dependencies": c.Dependencies, "stopped": c.Stopped,
	}
}

// askDirectory puts a directory tool's card to the user and waits for it.
func (e *Engine) askDirectory(ctx context.Context, s *Session, a config.Agent, req perms.Request, record *store.PermissionRecord) (perms.Decision, *store.PermissionRecord, bool) {
	req.ID = perms.NewRequestID()
	req.SessionID = s.ID
	req.Project, _ = s.Where()
	if root := e.rootOf(s); root != s.ID {
		req.Route, req.Agent = root, a.Name
	}
	record.ID = req.ID
	e.setState(s, StateDeciding)
	d, err := e.perms.Ask(ctx, req)
	if err != nil {
		record.Decision = "stopped"
		e.publishDecided(s, record)
		return perms.Decision{}, record, true
	}
	if d.Kind == perms.DecideOnce && req.Path != "" {
		d.Path = req.Path
	}
	record.Decision = string(d.Kind)
	record.Reason = d.Reason
	if d.Path != "" {
		record.Path = d.Path
	}
	e.publishDecided(s, record)
	return d, record, false
}

// recentProjects lists the configured projects, the one a conversation was
// last active in first.
func (e *Engine) recentProjects(cfg config.Config) []string {
	var out []string
	for _, sum := range e.store.List("") {
		if slices.Contains(cfg.Projects, sum.Project) && !slices.Contains(out, sum.Project) {
			out = append(out, sum.Project)
		}
	}
	for _, p := range cfg.Projects {
		if !slices.Contains(out, p) {
			out = append(out, p)
		}
	}
	return out
}
