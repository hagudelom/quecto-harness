package agent

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jesdga95/quecto-harness/internal/config"
	"github.com/jesdga95/quecto-harness/internal/perms"
	"github.com/jesdga95/quecto-harness/internal/routines"
	"github.com/jesdga95/quecto-harness/internal/store"
)

// A routine's run is an ordinary conversation that keeps its permission mode.
func TestRunPrompt(t *testing.T) {
	h := newHarness(t, "stream_plain.txt")
	project := h.session(t).Project
	id, err := h.engine.RunPrompt(project, "Nightly", "what is in this project", config.ModeAsk)
	if err != nil {
		t.Fatal(err)
	}
	s, err := h.engine.Get(id)
	if err != nil {
		t.Fatal(err)
	}
	waitIdle(t, s)
	doc := s.doc()
	if doc.Title != "Nightly" || doc.RoutineMode != config.ModeAsk || len(doc.Entries) < 2 || doc.Entries[0].From != "" {
		t.Fatalf("session = %q %q, %d entries", doc.Title, doc.RoutineMode, len(doc.Entries))
	}
}

// Only a routine's conversation takes a mode of its own.
func TestSetRoutineMode(t *testing.T) {
	h := newHarness(t, "stream_plain.txt")
	plain := h.session(t)
	if h.engine.SetRoutineMode(plain.ID, config.ModeFull) == nil {
		t.Error("an ordinary conversation took its own mode")
	}
	id, err := h.engine.RunPrompt(plain.Project, "Nightly", "what is in this project", config.ModeFull)
	if err != nil {
		t.Fatal(err)
	}
	s, err := h.engine.Get(id)
	if err != nil {
		t.Fatal(err)
	}
	waitIdle(t, s)
	if err := h.engine.SetRoutineMode(id, config.ModeAsk); err != nil {
		t.Fatal(err)
	}
	if got := s.doc().RoutineMode; got != config.ModeAsk {
		t.Errorf("mode = %q", got)
	}
}

// withRoutines gives the engine a routine store in the test's own directory.
func withRoutines(t *testing.T, h *harness) *routines.Store {
	t.Helper()
	r, err := routines.Open(filepath.Join(t.TempDir(), "routines.json"))
	if err != nil {
		t.Fatal(err)
	}
	h.engine.SetRoutines(r)
	return r
}

// A routine a conversation proposes is shown to the user even in full auto,
// and saved once allowed.
func TestScheduleSavesFromAConversation(t *testing.T) {
	h := newHarness(t, "stream_schedule.txt", "stream_plain.txt", "stream_plain.txt")
	store := withRoutines(t, h)
	h.cfg.Update(func(c *config.Config) { c.Mode = config.ModeFull })
	s := h.session(t)
	if _, err := h.engine.Send(s.ID, "check the tests every night", nil); err != nil {
		t.Fatal(err)
	}
	id := waitForCard(t, h, s.ID)
	if err := h.broker.Resolve(id, perms.Decision{Kind: perms.DecideOnce}); err != nil {
		t.Fatal(err)
	}
	waitIdle(t, s)
	if out := toolOutput(t, s, "schedule"); !strings.HasPrefix(out, "routine saved") {
		t.Errorf("schedule answered %q", out)
	}
	if n := len(store.List()); n != 1 {
		t.Errorf("%d routines saved, want 1", n)
	}
}

// A routine's run is not sent schedule, so a call to it is answered and
// saves nothing, even in full auto.
func TestRoutineRunCannotSchedule(t *testing.T) {
	h := newHarness(t, "stream_schedule.txt", "stream_plain.txt")
	store := withRoutines(t, h)
	project := h.session(t).Project
	id, err := h.engine.RunPrompt(project, "Nightly", "check the tests", config.ModeFull)
	if err != nil {
		t.Fatal(err)
	}
	s, err := h.engine.Get(id)
	if err != nil {
		t.Fatal(err)
	}
	waitIdle(t, s)
	if out := toolOutput(t, s, "schedule"); out != "schedule is not available in this conversation" {
		t.Errorf("schedule answered %q", out)
	}
	if n := len(store.List()); n != 0 {
		t.Errorf("a routine's run saved %d routines", n)
	}
}

// A routine runs in its own mode and in that of the runs above it, never above
// the global mode as it stands, so lowering the global mode reaches a turn
// already under way.
func TestARoutineFollowsTheLowerMode(t *testing.T) {
	h := newHarness(t)
	h.cfg.Update(func(c *config.Config) { c.Mode = config.ModeFull })
	parent := h.session(t)
	parent.mu.Lock()
	parent.RoutineMode = config.ModeAllowlist
	parent.mu.Unlock()
	child := newSession("sess_child00000000000", parent.Project, "local", "demo", config.ToolsetFull)
	child.Parent, child.RoutineMode = parent.ID, config.ModeFull
	h.engine.mu.Lock()
	h.engine.setLive(child)
	h.engine.mu.Unlock()

	if got := h.engine.toolPolicy(child, config.ModeFull); got != config.ModeAllowlist {
		t.Errorf("child under an allowlist routine runs in %q", got)
	}
	h.cfg.Update(func(c *config.Config) { c.Mode = config.ModeAsk })
	if got := h.engine.toolPolicy(child, config.ModeFull); got != config.ModeAsk {
		t.Errorf("after the global mode went to ask the child runs in %q", got)
	}
	plain := h.session(t)
	if got := h.engine.toolPolicy(plain, config.ModeFull); got != config.ModeFull {
		t.Errorf("an ordinary conversation runs in %q, want the turn's own", got)
	}
}

// A routine's conversation is offered no plan tools, so it is not put in plan
// mode.
func TestARoutineConversationRefusesPlanMode(t *testing.T) {
	h := newHarness(t, "stream_plain.txt")
	project := h.session(t).Project
	id, err := h.engine.RunPrompt(project, "Nightly", "what is in this project", config.ModeAsk)
	if err != nil {
		t.Fatal(err)
	}
	s, err := h.engine.Get(id)
	if err != nil {
		t.Fatal(err)
	}
	waitIdle(t, s)
	if err := h.engine.SetMode(id, config.WorkPlan); err == nil {
		t.Error("a routine's conversation went into plan mode")
	}
}

// A conversation saved with the earlier routine mark keeps its mode.
func TestTheEarlierRoutineMarkIsRead(t *testing.T) {
	var doc store.Session
	if err := json.Unmarshal([]byte(`{"id":"sess_old0000000000000","routine":{"mode":"ask"}}`), &doc); err != nil {
		t.Fatal(err)
	}
	if s := fromDoc(&doc); s.RoutineMode != config.ModeAsk {
		t.Fatalf("routine mode = %q, want ask", s.RoutineMode)
	}
	saved, err := json.Marshal(fromDoc(&doc).doc())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(saved), `"routine_mode":"ask"`) || strings.Contains(string(saved), `"routine":`) {
		t.Errorf("saved as %s", saved)
	}
}

// A run whose launcher is not loaded reads the launcher's mode from disk, so
// lowering it holds the run whichever one opens first. A chain that comes back
// to itself holds the run to ask.
func TestARoutineReadsItsLauncherFromDisk(t *testing.T) {
	h := newHarness(t)
	h.cfg.Update(func(c *config.Config) { c.Mode = config.ModeFull })
	parent := h.session(t)
	parent.mu.Lock()
	parent.RoutineMode = config.ModeAsk
	doc := parent.doc()
	parent.mu.Unlock()
	if err := h.engine.store.Save(doc); err != nil {
		t.Fatal(err)
	}
	h.engine.mu.Lock()
	delete(h.engine.live, parent.ID)
	h.engine.mu.Unlock()

	child := newSession("sess_child00000000001", parent.Project, "local", "demo", config.ToolsetFull)
	child.Parent, child.RoutineMode = parent.ID, config.ModeFull
	if got := h.engine.toolPolicy(child, config.ModeFull); got != config.ModeAsk {
		t.Errorf("child of a stored ask routine runs in %q", got)
	}
	loop := newSession("sess_loop000000000000", parent.Project, "local", "demo", config.ToolsetFull)
	loop.Parent, loop.RoutineMode = loop.ID, config.ModeFull
	if got := h.engine.toolPolicy(loop, config.ModeFull); got != config.ModeAsk {
		t.Errorf("a run that launched itself runs in %q", got)
	}
}

// Changing a routine's mode tells it and the live runs under it, so every
// window draws the limit the backend applies.
func TestARoutineModeChangeReachesItsRuns(t *testing.T) {
	h := newHarness(t)
	parent := h.session(t)
	parent.mu.Lock()
	parent.RoutineMode = config.ModeFull
	parent.mu.Unlock()
	child := newSession("sess_child00000000002", parent.Project, "local", "demo", config.ToolsetFull)
	child.Parent, child.RoutineMode = parent.ID, config.ModeFull
	h.engine.mu.Lock()
	h.engine.setLive(child)
	h.engine.mu.Unlock()

	if err := h.engine.SetRoutineMode(parent.ID, config.ModeAsk); err != nil {
		t.Fatal(err)
	}
	got := h.rec.ofType("routine_mode")
	if len(got) != 2 {
		t.Fatalf("routine_mode events = %d, want one for each conversation", len(got))
	}
	for _, e := range got {
		if e.Fields["mode"] == "full" && e.Fields["launcher"] != "ask" {
			t.Errorf("the run was told %v", e.Fields)
		}
	}
}

// A conversation reserved for a routine and left empty is given its prompt
// under the same id, and one that has it is not started again.
func TestARoutineRunUnderAnIDStartsOnce(t *testing.T) {
	h := newHarness(t, "stream_plain.txt")
	project := h.session(t).Project
	empty, err := h.engine.createAs("sess_routine000000000", project)
	if err != nil {
		t.Fatal(err)
	}
	if began, err := h.engine.Began(empty.ID); began || err != nil {
		t.Fatalf("an empty conversation began: %v %v", began, err)
	}
	id, err := h.engine.RunPromptAs(empty.ID, project, "Nightly", "what is in this project", config.ModeAsk)
	if err != nil || id != empty.ID {
		t.Fatalf("id %q, %v", id, err)
	}
	waitIdle(t, empty)
	if began, _ := h.engine.Began(id); !began || empty.doc().RoutineMode != config.ModeAsk {
		t.Fatalf("began %v, mode %q", began, empty.doc().RoutineMode)
	}
	before := len(empty.doc().Entries)
	if again, err := h.engine.RunPromptAs(id, project, "Nightly", "what is in this project", config.ModeAsk); err != nil || again != id {
		t.Fatalf("again %q, %v", again, err)
	}
	if after := len(empty.doc().Entries); after != before {
		t.Errorf("entries %d, then %d after a second start", before, after)
	}
}

// A routine's conversation that cannot be written is not run, so no turn
// happens in a conversation that would be lost.
func TestARoutineRunThatCannotBeSavedDoesNotStart(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("permissions do not bind root")
	}
	h := newHarness(t, "stream_plain.txt")
	project := h.session(t).Project
	if err := os.Chmod(h.paths.Sessions, 0o500); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(h.paths.Sessions, 0o700)
	if _, err := h.engine.RunPromptAs("sess_routine000000001", project, "Nightly", "what is in this project", config.ModeAsk); err == nil {
		t.Fatal("a run that could not be saved started")
	}
	if n := h.replay.Count(); n != 0 {
		t.Errorf("the model was asked %d times", n)
	}
}

// A conversation that holds only the prompt saved ahead of its turn has not
// begun, and is given its turn once under the same id.
func TestAPreparedPromptIsNotATurn(t *testing.T) {
	h := newHarness(t, "stream_plain.txt")
	project := h.session(t).Project
	s, err := h.engine.createAs("sess_routine000000002", project)
	if err != nil {
		t.Fatal(err)
	}
	prepared := Steer{Text: "what is in this project"}.entry(config.WorkExecute, false)
	prepared.Meta[preparedKey] = true
	s.mu.Lock()
	s.Entries = append(s.Entries, prepared)
	s.mu.Unlock()
	if began, err := h.engine.Began(s.ID); began || err != nil {
		t.Fatalf("a prepared prompt began: %v %v", began, err)
	}
	if _, err := h.engine.RunPromptAs(s.ID, project, "Nightly", "what is in this project", config.ModeAsk); err != nil {
		t.Fatal(err)
	}
	waitIdle(t, s)
	users := 0
	for _, e := range s.doc().Entries {
		if e.Kind == "user" {
			users++
			if e.Meta[preparedKey] == true {
				t.Error("the prepared prompt stayed")
			}
		}
	}
	if users != 1 || h.replay.Count() != 1 {
		t.Errorf("user entries %d, model calls %d, want one each", users, h.replay.Count())
	}
}
