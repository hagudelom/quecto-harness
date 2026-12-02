package agent

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/jesdga95/quecto-harness/internal/config"
	"github.com/jesdga95/quecto-harness/internal/llm"
	"github.com/jesdga95/quecto-harness/internal/perms"
	"github.com/jesdga95/quecto-harness/internal/routines"
	"github.com/jesdga95/quecto-harness/internal/store"
	"github.com/jesdga95/quecto-harness/internal/tools"
)

// SetRoutines gives the schedule tool somewhere to save.
func (e *Engine) SetRoutines(r *routines.Store) { e.routines = r }

// RunPrompt starts a conversation for a routine, which works in mode.
func (e *Engine) RunPrompt(project, title, prompt string, mode config.Mode) (string, error) {
	return e.RunPromptAs(store.NewID(), project, title, prompt, mode)
}

// preparedKey marks the prompt a routine's conversation is saved with before
// its turn starts. The turn's own message replaces it.
const preparedKey = "routine_prepared"

// RunPromptAs is RunPrompt under an id chosen ahead. A conversation under that
// id whose turn started was started by an earlier attempt and is not started
// again; one left empty, or holding only the prompt saved ahead, is given its
// prompt.
func (e *Engine) RunPromptAs(id, project, title, prompt string, mode config.Mode) (string, error) {
	s, err := e.Get(id)
	if errors.Is(err, ErrNotFound) {
		s, err = e.createAs(id, project)
	}
	if err != nil {
		return "", err
	}
	if began, err := e.Began(id); err != nil || began {
		return id, err
	}
	s.mu.Lock()
	s.Entries = slices.DeleteFunc(s.Entries, func(en store.Entry) bool { return en.Meta[preparedKey] == true })
	s.mu.Unlock()
	// The conversation is on disk as a routine's, with its prompt, before
	// the turn starts. A turn never runs in one that cannot be kept, and one
	// that ran is seen to have begun.
	s.mu.Lock()
	s.RoutineMode, s.Title, s.Named = mode, store.Title(title), true
	// The notes the turn starts with are read now, so the conversation saved
	// ahead holds what the turn's own save writes.
	if len(s.Entries) == 0 {
		e.loadMemory(s)
	}
	doc := s.doc()
	first := Steer{Text: prompt}.entry(s.Mode, false)
	first.Meta[preparedKey] = true
	s.mu.Unlock()
	doc.Entries = append(doc.Entries, first)
	if err := e.store.Save(doc); err != nil {
		return "", routines.NotStarted(fmt.Errorf("Save the routine's conversation: %w", err))
	}
	if _, err := e.deliver(s, prompt, nil); err != nil {
		return s.ID, err
	}
	e.save(s)
	return s.ID, nil
}

// Began reports whether the turn of the conversation under id started: it
// holds a message other than the prompt saved ahead of the turn. One that is
// not there has not; one that cannot be read answers the error.
func (e *Engine) Began(id string) (bool, error) {
	s, err := e.Get(id)
	if errors.Is(err, ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	i := s.lastUserEntry()
	return i >= 0 && s.Entries[i].Meta[preparedKey] != true, nil
}

// SetRoutineMode changes the mode of a conversation a routine started. Any
// other conversation follows the global one.
func (e *Engine) SetRoutineMode(id string, mode config.Mode) error {
	s, err := e.Get(id)
	if err != nil {
		return err
	}
	if mode != config.ModeAsk && mode != config.ModeAllowlist && mode != config.ModeFull {
		return errors.New("Permissions must be ask, allowlist or full")
	}
	s.mu.Lock()
	if s.RoutineMode == "" {
		s.mu.Unlock()
		return errors.New("This conversation follows the global permissions")
	}
	s.RoutineMode = mode
	s.mu.Unlock()
	e.save(s)
	e.publishRoutineModes(s.ID)
	return nil
}

// publishRoutineModes tells a conversation and the live runs under it the
// routine modes they now run under, so every window draws the same limit.
func (e *Engine) publishRoutineModes(root string) {
	e.mu.Lock()
	live := make([]*Session, 0, len(e.live))
	for _, s := range e.live {
		live = append(live, s)
	}
	e.mu.Unlock()
	for _, s := range live {
		if !e.launchedBy(s, root) {
			continue
		}
		s.mu.Lock()
		own := s.RoutineMode
		s.mu.Unlock()
		e.publish(s.ID, ev("routine_mode", map[string]any{
			"mode": string(own), "launcher": string(e.LauncherRoutineMode(s.ID)),
		}))
	}
}

// launchedBy reports whether s is root or one of the live runs under it.
func (e *Engine) launchedBy(s *Session, root string) bool {
	seen := map[string]bool{}
	for cur := s; cur != nil && !seen[cur.ID]; {
		if cur.ID == root {
			return true
		}
		seen[cur.ID] = true
		cur.mu.Lock()
		parent := cur.Parent
		cur.mu.Unlock()
		e.mu.Lock()
		cur = e.live[parent]
		e.mu.Unlock()
	}
	return false
}

// Running reports whether a conversation has a turn under way.
func (e *Engine) Running(session string) bool { return e.LiveState(session) != StateIdle }

// scheduled reads a schedule call into the routine it proposes.
func scheduled(a tools.ScheduleArgs) (routines.Routine, error) {
	r := routines.Routine{Name: a.Name, Prompt: a.Prompt, Repeat: a.Repeat, Time: a.Time,
		Date: a.Date, Mode: config.Mode(a.Mode), Enabled: true, CatchUp: a.CatchUp == nil || *a.CatchUp}
	if a.Repeat == routines.RepeatWeekly {
		found := false
		for d := time.Sunday; d <= time.Saturday; d++ {
			if strings.EqualFold(d.String(), a.Day) {
				r.Day, found = d, true
			}
		}
		if !found {
			return r, errors.New("schedule: day must be a day of the week, such as monday")
		}
	}
	if err := r.Check(); err != nil {
		return r, fmt.Errorf("schedule: %w", err)
	}
	return r, nil
}

// proposal is the routine as the permission card shows it.
func proposal(r routines.Routine) string {
	when := map[string]string{routines.RepeatDaily: "Every day", routines.RepeatWeekdays: "Weekdays",
		routines.RepeatWeekly: "Every " + r.Day.String(), routines.RepeatOnce: "Once on " + r.Date}[r.Repeat]
	mode := map[config.Mode]string{config.ModeAsk: "Ask", config.ModeAllowlist: "Allowlist",
		config.ModeFull: "Full auto"}[r.Mode]
	at := r.Time
	if t, err := time.Parse("15:04", r.Time); err == nil {
		at = t.Format("3:04 PM")
	}
	return fmt.Sprintf("%s · %s at %s · %s\n\n%s", r.Name, when, at, mode, r.Prompt)
}

// createRoutine saves an approved proposal in the conversation's project.
func (e *Engine) createRoutine(s *Session, r routines.Routine) (string, error) {
	if e.routines == nil {
		return "", errors.New("schedule: routines are not running in this harness")
	}
	// The routine runs in the conversation's project on the clock of the
	// person who asked for it, so a project since removed refuses it.
	s.mu.Lock()
	r.Project, r.Zone = s.Project, s.calendarZone()
	scratch := s.Scratch
	s.mu.Unlock()
	if scratch || !e.cfg.HasProject(r.Project) {
		return "", errors.New("schedule: this conversation's folder is not a project, so a routine could not run in it")
	}
	saved, err := e.routines.Save(r)
	if err != nil {
		return "", fmt.Errorf("schedule: %w", err)
	}
	return "routine saved, next run " + saved.Next.Format("2006-01-02 15:04"), nil
}

// toolPolicy is the permission mode a session's tools run under. A routine
// runs in the mode set for it and for the runs above it, but never above the
// global mode as it stands now, so lowering either reaches a turn under way.
func (e *Engine) toolPolicy(s *Session, fallback config.Mode) config.Mode {
	mode := e.routineCeiling(s)
	if mode == "" {
		return fallback
	}
	if global := e.cfg.Config().Mode; modeRank(global) < modeRank(mode) {
		return global
	}
	return mode
}

// routineCeiling is the lowest routine mode on a conversation and on the ones
// that launched it, read from disk for one not loaded. Empty when no routine
// started any of them. A launcher that cannot be read, or a chain that comes
// back to itself, holds the run to ask.
func (e *Engine) routineCeiling(s *Session) config.Mode {
	var mode config.Mode
	lower := func(m config.Mode) {
		if m != "" && (mode == "" || modeRank(m) < modeRank(mode)) {
			mode = m
		}
	}
	s.mu.Lock()
	m, parent := s.RoutineMode, s.Parent
	s.mu.Unlock()
	lower(m)
	seen := map[string]bool{s.ID: true}
	for parent != "" {
		if seen[parent] {
			return config.ModeAsk
		}
		seen[parent] = true
		e.mu.Lock()
		up := e.live[parent]
		e.mu.Unlock()
		if up != nil {
			up.mu.Lock()
			m, parent = up.RoutineMode, up.Parent
			up.mu.Unlock()
		} else {
			doc, err := e.store.Load(parent)
			if errors.Is(err, store.ErrNotFound) {
				break
			}
			if err != nil {
				return config.ModeAsk
			}
			m, parent = routineMode(doc), doc.Parent
		}
		lower(m)
	}
	return mode
}

// LauncherRoutineMode is the lowest routine mode on the runs that launched a
// conversation, which holds its tools below its own. Empty when none has one.
func (e *Engine) LauncherRoutineMode(id string) config.Mode {
	s, err := e.Get(id)
	if err != nil {
		return ""
	}
	s.mu.Lock()
	parent := s.Parent
	s.mu.Unlock()
	if parent == "" {
		return ""
	}
	up, err := e.Get(parent)
	if errors.Is(err, ErrNotFound) {
		return ""
	}
	if err != nil {
		return config.ModeAsk
	}
	return e.routineCeiling(up)
}

// modeRank orders the modes by how much runs without a card.
func modeRank(m config.Mode) int {
	switch m {
	case config.ModeFull:
		return 2
	case config.ModeAllowlist:
		return 1
	}
	return 0
}

// routineRefusal closes a request no approval could authorize, since nobody
// is there to give one: a write outside the project and a command left
// running in the background.
func routineRefusal(s *Session, runner *tools.Runner, call llm.ToolCall, record *store.PermissionRecord) (perms.Decision, bool) {
	if !s.inRoutine() {
		return perms.Decision{}, false
	}
	var reason string
	switch call.Function.Name {
	case "write", "edit":
		if err := runner.CheckWrite(record.Path); err != nil {
			reason = err.Error()
		}
	case "bash":
		if runner.ShellBackground(json.RawMessage(call.Function.Arguments)) {
			reason = "Routine commands must finish in the foreground"
		}
	}
	if reason == "" {
		return perms.Decision{}, false
	}
	record.Decision, record.Reason = string(perms.DecideDeny), reason
	return perms.Decision{Kind: perms.DecideDeny, Reason: reason}, true
}
