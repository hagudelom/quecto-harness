package agent

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/jesdga95/quecto-harness/internal/llm"
	"github.com/jesdga95/quecto-harness/internal/search"
	"github.com/jesdga95/quecto-harness/internal/store"
	"github.com/jesdga95/quecto-harness/internal/tools"
)

// scratchHarness is a harness whose engine makes scratch folders.
func scratchHarness(t *testing.T) *harness {
	h := newHarness(t)
	h.engine.SetScratchRoot(h.paths.Scratch)
	return h
}

// reopen builds a second engine over the same state, the way a restart does.
func (h *harness) reopen(t *testing.T) *Engine {
	t.Helper()
	st, err := store.Open(h.paths.Sessions)
	if err != nil {
		t.Fatal(err)
	}
	blobs, err := store.OpenFiles(h.paths.Files)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	e := NewEngine(ctx, h.cfg, st, blobs, Clients{Pool: llm.NewPool()}, search.NewProviders(), h.broker, h.rec)
	e.SetScratchRoot(h.paths.Scratch)
	t.Cleanup(func() {
		cancel()
		e.Wait(5 * time.Second)
	})
	return e
}

// moveCall is a change_directory call naming dir.
func moveCall(dir string) llm.ToolCall {
	return llm.ToolCall{ID: "call_0", Type: "function", Function: llm.FunctionCall{
		Name: "change_directory", Arguments: `{"path":` + strconv.Quote(dir) + `}`,
	}}
}

func movedEntries(s *Session) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, e := range s.Entries {
		if e.Kind == "moved" {
			n++
		}
	}
	return n
}

// A conversation started without a project works in a folder of its own,
// which goes when the conversation does.
func TestAScratchConversationGoesWithItsFolder(t *testing.T) {
	h := scratchHarness(t)
	s, err := h.engine.CreateScratch()
	if err != nil {
		t.Fatal(err)
	}
	dir, scratch := s.Where()
	if !scratch || !store.IsScratch(h.paths.Scratch, dir) {
		t.Fatalf("project = %s, scratch = %v", dir, scratch)
	}
	if h.cfg.HasProject(dir) {
		t.Error("the scratch folder was added to the project list")
	}
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := h.engine.Delete(s.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Errorf("the folder is still there after the delete: %v", err)
	}
}

// Moving to a registered project copies the new file, keeps the one the
// project already had, and survives a restart with one note and the scratch
// folder still there for a sweep to pass over.
func TestAMoveOutOfScratchSurvivesARestart(t *testing.T) {
	h := scratchHarness(t)
	s, err := h.engine.CreateScratch()
	if err != nil {
		t.Fatal(err)
	}
	dir, _ := s.Where()
	os.WriteFile(filepath.Join(dir, "new.txt"), []byte("new"), 0o600)
	os.WriteFile(filepath.Join(dir, "file.txt"), []byte("from scratch"), 0o600)

	runner, err := tools.NewRunner(dir, h.cfg.Config())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.engine.changeDirectory(s, runner, moveCall(h.project), h.project); err != nil {
		t.Fatal(err)
	}
	if runner.Outside(filepath.Join(h.project, "file.txt")) {
		t.Error("the folder is not reachable for the rest of the turn")
	}
	if p, _ := s.Where(); p != dir {
		t.Errorf("the project moved before the turn ended: %s", p)
	}
	h.engine.applyMove(s)

	e := h.reopen(t)
	r, err := e.Get(s.ID)
	if err != nil {
		t.Fatal(err)
	}
	e.applyMove(r)
	if p, scratch := r.Where(); p != h.project || scratch {
		t.Errorf("after a restart project = %s, scratch = %v", p, scratch)
	}
	if n := movedEntries(r); n != 1 {
		t.Errorf("the transcript has %d move notes, want 1", n)
	}
	if b, _ := os.ReadFile(filepath.Join(h.project, "file.txt")); string(b) != "one\ntwo\n" {
		t.Errorf("the project's own file = %q, want it kept", b)
	}
	if b, _ := os.ReadFile(filepath.Join(h.project, "new.txt")); string(b) != "new" {
		t.Errorf("the new file = %q", b)
	}
	if r.Carried == nil || r.Carried.Copied != 1 || r.Carried.There != 1 {
		t.Errorf("carried = %+v", r.Carried)
	}
	// The scratch folder holds a file the move did not bring, so it stays
	// while the conversation names it.
	e.sweepOnce(time.Now().Add(30 * 24 * time.Hour))
	if _, err := os.Stat(filepath.Join(dir, "file.txt")); err != nil {
		t.Errorf("the left folder went in a sweep: %v", err)
	}
}

// A move cut off between the switch and the copy finishes the copy on the
// next start, once.
func TestACutOffCopyFinishesOnce(t *testing.T) {
	h := scratchHarness(t)
	s, err := h.engine.CreateScratch()
	if err != nil {
		t.Fatal(err)
	}
	dir, _ := s.Where()
	os.WriteFile(filepath.Join(dir, "new.txt"), []byte("new"), 0o600)
	s.mu.Lock()
	s.Project, s.Scratch, s.LeftIn = h.project, false, dir
	s.mu.Unlock()
	h.engine.save(s)

	e := h.reopen(t)
	r, err := e.Get(s.ID)
	if err != nil {
		t.Fatal(err)
	}
	e.applyMove(r)
	e.applyMove(r)
	if n := movedEntries(r); n != 1 {
		t.Errorf("the transcript has %d move notes, want 1", n)
	}
	if _, err := os.Stat(filepath.Join(h.project, "new.txt")); err != nil {
		t.Errorf("the file was not copied: %v", err)
	}
}

// A run a conversation launched cannot move it, and a folder that changed
// after it was approved is not moved to.
func TestAMoveIsTheLaunchersAndOfTheApprovedFolder(t *testing.T) {
	h := scratchHarness(t)
	s, err := h.engine.CreateScratch()
	if err != nil {
		t.Fatal(err)
	}
	dir, _ := s.Where()
	runner, _ := tools.NewRunner(dir, h.cfg.Config())

	run := newSession(store.NewID(), dir, h.agent.ID, h.agent.Model, "")
	run.Parent = s.ID
	if _, err := h.engine.changeDirectory(run, runner, moveCall(h.project), ""); err == nil {
		t.Error("a run moved the conversation")
	}

	other := t.TempDir()
	if _, err := h.engine.changeDirectory(s, runner, moveCall(other), filepath.Join(other, "elsewhere")); err == nil {
		t.Error("a folder other than the approved one was taken")
	}
	if _, err := h.engine.changeDirectory(s, runner, moveCall(h.paths.Scratch), ""); err == nil {
		t.Error("the scratch root was taken as a project")
	}
}
