package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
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
// that needs no existing project. The record is on disk before the id is
// handed out; a folder whose record could not be written is removed again.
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
	info, err := os.Lstat(dir)
	if err != nil {
		os.RemoveAll(dir)
		return nil, err
	}
	s := newSession(store.NewID(), dir, a.ID, a.Model, e.cfg.Config().Toolset)
	s.Scratch, s.ScratchID, s.scratchInfo = true, store.FileID(info), info
	s.mu.Lock()
	doc := s.doc()
	s.mu.Unlock()
	if err := e.store.Save(doc); err != nil {
		os.RemoveAll(dir)
		return nil, err
	}
	e.mu.Lock()
	e.live[s.ID] = s
	e.mu.Unlock()
	return s, nil
}

// commit writes the session now and reports whether the disk took it, for
// the steps a later one depends on. Any write under way finishes first, so an
// older snapshot cannot land after this one.
func (e *Engine) commit(s *Session) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	e.waitSavedLocked(s)
	if s.gone {
		return ErrNotFound
	}
	s.dirty, s.durable = false, false
	return e.store.Save(s.doc())
}

// claims lists every folder a session names, on disk or only in memory. ok
// is false while a session file could not be read.
func (e *Engine) claims() ([]string, bool) {
	claims, ok := e.store.Claims()
	for _, s := range e.liveSessions() {
		s.mu.Lock()
		claims = append(claims, s.Project, s.Pending, s.LeftIn)
		s.mu.Unlock()
	}
	return claims, ok
}

// removeScratch deletes the scratch folder a deleted conversation worked in,
// when it is still the folder made for it: the one this process saw, or the
// one with the identity kept. It is left while any session names it, while a
// session file cannot be read, since that one may, and when it cannot be
// confirmed as the same folder.
func (e *Engine) removeScratch(dir string, made os.FileInfo, madeID string) {
	if !store.IsScratch(e.scratch, dir) {
		return
	}
	same := func(now fs.FileInfo) bool {
		if made != nil {
			return os.SameFile(now, made)
		}
		return madeID != "" && store.FileID(now) == madeID
	}
	claims, ok := e.claims()
	if !ok {
		log.Printf("%s is left behind: a session file could not be read", dir)
		return
	}
	for _, c := range claims {
		if filepath.Clean(c) == filepath.Clean(dir) {
			return
		}
	}
	// The folder is checked once it is out of the way, so one put under its
	// name meanwhile is never the one removed.
	if err := store.RemoveAside(e.scratch, dir, same); err != nil && !errors.Is(err, os.ErrNotExist) {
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
	e.store.Reread()
	claims, ok := e.claims()
	if !ok {
		log.Printf("scratch sweep skipped: a session file could not be read")
		return nil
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
// call needs none. refused is why a folder that cannot be used is turned
// down without a card, outside full mode, so the tool never resolves it
// afresh with nobody having seen it.
func (e *Engine) directoryRequest(s *Session, call llm.ToolCall, mode config.Mode) (req perms.Request, ask bool, refused error) {
	var args directoryArgs
	json.Unmarshal([]byte(call.Function.Arguments), &args)
	req = perms.Request{Tool: call.Function.Name, Args: string(call.Function.Arguments)}
	if call.Function.Name == "request_directory" && strings.TrimSpace(args.Path) == "" {
		// The picker is the user's own act, so it is shown in every mode.
		return req, true, nil
	}
	if call.Function.Name == "change_directory" && s.Parent != "" {
		return req, false, nil
	}
	real, err := e.folderFor(args.Path)
	if mode == config.ModeFull {
		return req, false, nil
	}
	if err != nil {
		return req, false, err
	}
	req.Path = real
	return req, true, nil
}

// changeDirectory grants the folder at once and moves the conversation there
// when the turn ends. approved is the folder the card showed, if any. Nothing
// is granted unless the disk keeps it.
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
	before := s.moveState()
	// A move asked for earlier in the turn is replaced, and the access it
	// granted for its own folder goes with it.
	if s.PendingGrant && s.Pending != real {
		s.Folders = slices.DeleteFunc(s.Folders, func(f string) bool { return f == s.Pending })
	}
	// Asking again for the same folder keeps whether the move granted it.
	grant := s.PendingGrant && s.Pending == real
	s.Pending, s.pendingInfo, s.PendingGrant = real, info, grant
	if !slices.Contains(s.Folders, real) {
		s.Folders = append(s.Folders, real)
		s.PendingGrant = true
	}
	s.mu.Unlock()
	if err := e.commit(s); err != nil {
		s.mu.Lock()
		s.restoreMove(before)
		s.mu.Unlock()
		return tools.Result{}, fmt.Errorf("save the move: %w", err)
	}
	s.mu.Lock()
	runner.Folders = slices.Clone(s.Folders)
	s.mu.Unlock()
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
	before := s.moveState()
	if real != s.Project && !slices.Contains(s.Folders, real) {
		s.Folders = append(s.Folders, real)
	}
	// Granted on its own, the folder stays when a move to it does not happen.
	if real == s.Pending {
		s.PendingGrant = false
	}
	s.mu.Unlock()
	if err := e.commit(s); err != nil {
		s.mu.Lock()
		s.restoreMove(before)
		s.mu.Unlock()
		return tools.Result{}, fmt.Errorf("save the folder: %w", err)
	}
	s.mu.Lock()
	runner.Folders = slices.Clone(s.Folders)
	s.mu.Unlock()
	if args.Path == "" {
		return tools.Result{Output: "The user chose " + real + ". This conversation can reach it now."}, nil
	}
	return tools.Result{Output: "This conversation can reach " + real + " now."}, nil
}

// applyMove moves the conversation to the folder change_directory named, and
// copies a scratch folder's files once the move is on disk. It runs when a
// turn ends and again before the next one starts, which finishes a copy a
// restart cut off. The page is told only of steps the disk kept.
func (e *Engine) applyMove(s *Session) {
	s.mu.Lock()
	pending, info := s.Pending, s.pendingInfo
	s.mu.Unlock()
	changed := false
	if pending != "" {
		changed = e.moveTo(s, pending, info)
	}
	if e.carry(s) {
		changed = true
	}
	if changed {
		project, _ := s.Where()
		e.publish(s.ID, ev("moved", map[string]any{"project": project}))
	}
}

// moveState is what a move changes, kept to put back when the disk refuses
// the change.
type moveState struct {
	project, pending, leftIn, leftInID, carryTo, carryToID string
	scratch, grant                                         bool
	folders                                                []string
	carried                                                *store.Carried
	info                                                   os.FileInfo
	entries                                                int
}

// moveState takes the fields a move changes. The caller holds the lock.
func (s *Session) moveState() moveState {
	return moveState{s.Project, s.Pending, s.LeftIn, s.LeftInID, s.CarryTo, s.CarryToID,
		s.Scratch, s.PendingGrant, slices.Clone(s.Folders), s.Carried, s.pendingInfo, len(s.Entries)}
}

// restoreMove puts them back. The caller holds the lock.
func (s *Session) restoreMove(m moveState) {
	s.Project, s.Pending, s.LeftIn, s.LeftInID, s.CarryTo, s.CarryToID = m.project, m.pending, m.leftIn, m.leftInID, m.carryTo, m.carryToID
	s.Scratch, s.PendingGrant, s.Folders, s.Carried, s.pendingInfo = m.scratch, m.grant, m.folders, m.carried, m.info
	s.Entries = s.Entries[:m.entries]
}

// moveTo switches the project and reports whether the disk kept a change. A
// folder that moved, changed, or was approved before a restart is not moved
// to, and the access the move granted for it is taken back. A change the
// disk refuses is undone in memory as well, so the next turn tries again.
func (e *Engine) moveTo(s *Session, pending string, info os.FileInfo) bool {
	var err error
	if info == nil {
		err = errors.New("the harness restarted before the move was made: ask for it again")
	}
	real := pending
	if err == nil {
		real, err = config.ResolveProject(pending)
	}
	if err == nil && real != pending {
		err = fmt.Errorf("%s now leads to %s", pending, real)
	}
	if err == nil {
		if now, serr := os.Stat(real); serr != nil || !os.SameFile(now, info) {
			err = fmt.Errorf("%s is not the folder that was approved", pending)
		}
	}
	if err == nil && !e.cfg.HasProject(real) {
		_, err = e.cfg.AddProject(real)
	}
	s.mu.Lock()
	before := s.moveState()
	if err != nil {
		if s.PendingGrant {
			s.Folders = slices.DeleteFunc(s.Folders, func(f string) bool { return f == pending })
		}
		s.Pending, s.pendingInfo, s.PendingGrant = "", nil, false
		s.appendEntry(store.Entry{Kind: "moved", Role: "system", Visible: true,
			Meta: map[string]any{"to": pending, "error": err.Error()}})
	} else {
		s.Project, s.Pending, s.pendingInfo, s.PendingGrant = real, "", nil, false
		s.Folders = slices.DeleteFunc(s.Folders, func(f string) bool { return f == real })
		if before.scratch {
			// The copy follows once this is on disk. The folders are named
			// with their identities, so a copy a restart cut off goes only
			// from the folder left to the folder moved to.
			s.Scratch, s.LeftIn, s.CarryTo, s.Carried = false, before.project, real, nil
			// The folder left is checked against what it was when it was made,
			// not when the move happened.
			s.LeftInID, s.CarryToID = s.ScratchID, store.FileID(info)
			s.leftInfo, s.carryInfo = s.scratchInfo, info
		} else {
			s.appendEntry(store.Entry{Kind: "moved", Role: "system", Visible: true, Meta: map[string]any{"to": real}})
		}
	}
	s.mu.Unlock()
	if cerr := e.commit(s); cerr != nil {
		s.mu.Lock()
		s.restoreMove(before)
		s.mu.Unlock()
		e.publish(s.ID, ev("error", map[string]any{"kind": "save", "message": "The move to " + pending + " was not saved: " + cerr.Error()}))
		return false
	}
	return true
}

// carry copies the files of the scratch folder a move left into the folder it
// moved to, once, and reports whether the disk kept the result. Each folder is
// opened once and the open folder is checked against the one the move named,
// by what this process saw or by the identity kept on disk; the copy runs
// between those open folders. A folder that cannot be opened leaves the copy
// due, tried again before the next turn. A source that is gone, a folder
// replaced, or one whose identity cannot be confirmed is recorded, and
// nothing is copied.
func (e *Engine) carry(s *Session) bool {
	s.mu.Lock()
	from, fromID, to, toID := s.LeftIn, s.LeftInID, s.CarryTo, s.CarryToID
	fromSeen, toSeen := s.leftInfo, s.carryInfo
	// A record that left a folder without naming where its files go keeps
	// them due and the folder held, with nothing guessed and no note.
	due := s.LeftIn != "" && s.Carried == nil && to != ""
	s.mu.Unlock()
	if !due {
		return false
	}
	c := store.Carried{To: to}
	retry := func(err error) bool {
		e.publish(s.ID, ev("error", map[string]any{"kind": "move",
			"message": "The files of this conversation's earlier folder were not copied yet: " + err.Error() + ". The copy is tried again before the next turn."}))
		return false
	}
	switch src, serr := os.OpenRoot(from); {
	case errors.Is(serr, os.ErrNotExist):
		c.Gone = true
	case serr != nil:
		return retry(serr)
	default:
		defer src.Close()
		dst, derr := os.OpenRoot(to)
		if derr != nil {
			return retry(derr)
		}
		defer dst.Close()
		switch {
		case !sameFolder(src, fromSeen, fromID):
			c.Reason = "the folder this conversation left could not be confirmed as the same one"
		case !sameFolder(dst, toSeen, toID):
			c.Reason = "the folder this conversation moved to could not be confirmed as the same one"
		default:
			got, err := store.CarryRoots(src, dst)
			if err != nil {
				return retry(err)
			}
			got.To = to
			c = got
		}
	}
	s.mu.Lock()
	before := s.moveState()
	s.Carried = &c
	s.leftInfo, s.carryInfo = nil, nil
	s.appendEntry(store.Entry{Kind: "moved", Role: "system", Visible: true, Meta: movedMeta(&c)})
	s.mu.Unlock()
	if err := e.commit(s); err != nil {
		s.mu.Lock()
		s.restoreMove(before)
		s.leftInfo, s.carryInfo = fromSeen, toSeen
		s.mu.Unlock()
		e.publish(s.ID, ev("error", map[string]any{"kind": "save", "message": err.Error()}))
		return false
	}
	return true
}

// sameFolder reports whether an open folder is the one a move named: the one
// this process saw, or else the one whose identity was kept. Without either
// it cannot be confirmed.
func sameFolder(r *os.Root, seen os.FileInfo, id string) bool {
	now, err := r.Stat(".")
	if err != nil {
		return false
	}
	if seen != nil {
		return os.SameFile(now, seen)
	}
	return id != "" && store.FileID(now) == id
}

// movedMeta is what the transcript shows of a move out of a scratch folder.
func movedMeta(c *store.Carried) map[string]any {
	return map[string]any{
		"to": c.To, "copied": c.Copied, "there": c.There, "failed": c.Failed,
		"held": c.Held, "dependencies": c.Dependencies, "stopped": c.Stopped, "gone": c.Gone, "reason": c.Reason,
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
