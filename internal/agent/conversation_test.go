package agent

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jesdga95/quecto-harness/internal/config"
	"github.com/jesdga95/quecto-harness/internal/llm"
	"github.com/jesdga95/quecto-harness/internal/store"
)

func TestConversationAgentSurvivesDefaultAndReopen(t *testing.T) {
	h := newHarness(t, "stream_plain.txt", "stream_plain.txt")
	a := h.session(t)
	b := h.session(t)
	other := h.addAgent(t, "Other", h.url, "Delta3.8-27B Q5")
	if _, _, err := h.cfg.UpdateAgent(other.ID, func(a *config.Agent) { a.Effort = config.EffortHigh }); err != nil {
		t.Fatal(err)
	}
	b.mu.Lock()
	b.caps = llm.Caps{Known: true}
	b.prepared = true
	b.features = llm.Features{Documents: true}
	b.ContextBase = &store.ContextBase{Tools: 200}
	b.Effort = config.EffortLow
	b.appendEntry(store.Entry{Kind: "assistant", InContext: true, Usage: &store.CallUsage{Reported: true, Prompt: 100}})
	b.mu.Unlock()
	if err := h.engine.UseAgent(b.ID, other.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := h.cfg.SelectAgent(other.ID); err != nil {
		t.Fatal(err)
	}
	fresh, err := h.engine.Create(h.project)
	if err != nil || fresh.AgentID != other.ID {
		t.Fatal("new conversation did not take the new default", err)
	}
	h.engine.mu.Lock()
	delete(h.engine.live, b.ID)
	h.engine.mu.Unlock()
	b, err = h.engine.Open(b.ID)
	if err != nil {
		t.Fatal(err)
	}
	b.mu.Lock()
	_, anchor := b.lastMeasured()
	stale := b.Effort != "" || b.prepared || b.features.Documents || b.caps.Known || b.ContextBase != nil || anchor != nil
	b.mu.Unlock()
	if stale {
		t.Fatal("reopening restored the previous model's measurements")
	}
	if len(h.replay.Queries) != 0 || len(h.replay.Loads) != 0 {
		t.Fatal("selecting or opening read the model")
	}
	for _, s := range []*Session{a, b} {
		if _, err := h.engine.Send(s.ID, "Answer", nil); err != nil {
			t.Fatal(err)
		}
		waitIdle(t, s)
	}
	if h.replay.Body(0)["model"] != h.agent.Model || h.replay.Body(1)["model"] != other.Model || h.replay.Body(1)["reasoning_effort"] != "high" {
		t.Fatal("wrong model or inherited effort")
	}
}

func TestConversationAgentPinnedAcrossRemoval(t *testing.T) {
	h := newHarness(t, "stream_hold_usage.txt", "stream_plain.txt")
	s := h.session(t)
	other := h.addAgent(t, "Other", h.url, "Beta-30B")
	if err := h.engine.UseAgent(s.ID, other.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := h.engine.Send(s.ID, "Start", nil); err != nil {
		t.Fatal(err)
	}
	select {
	case <-h.replay.paused:
	case <-time.After(5 * time.Second):
		t.Fatal("stream did not start")
	}
	if _, err := h.cfg.RemoveAgent(other.ID); err != nil {
		t.Fatal(err)
	}
	if err := h.engine.UseAgent(s.ID, h.agent.ID); !errors.Is(err, ErrBusy) {
		t.Fatalf("busy choice: %v", err)
	}
	if h.engine.busy(other.ID) != 1 || h.engine.busy(h.agent.ID) != 0 || h.replay.Body(0)["model"] != other.Model {
		t.Fatal("the running turn changed owner")
	}
	if _, err := h.engine.Stop(s.ID); err != nil {
		t.Fatal(err)
	}
	waitIdle(t, s)
	doc, err := h.store.Load(s.ID)
	if err != nil || doc.Agent != other.ID {
		t.Fatal("replaced before the next turn", err)
	}
	if _, err := h.engine.Open(s.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := h.engine.Send(s.ID, "Next", nil); err != nil {
		t.Fatal(err)
	}
	waitIdle(t, s)
	doc, err = h.store.Load(s.ID)
	if err != nil || doc.Agent != h.agent.ID || h.replay.Body(1)["model"] != h.agent.Model {
		t.Fatal("replacement was not used and saved", err)
	}
}

func TestAgentChangeRacesSend(t *testing.T) {
	h := newHarness(t, "stream_hold_usage.txt")
	s := h.session(t)
	other := h.addAgent(t, "Other", h.url, "Beta-30B")
	start := make(chan struct{})
	choice := make(chan error, 1)
	go func() { <-start; choice <- h.engine.UseAgent(s.ID, other.ID) }()
	close(start)
	if _, err := h.engine.Send(s.ID, "Start", nil); err != nil {
		t.Fatal(err)
	}
	err := <-choice
	winner := other
	if errors.Is(err, ErrBusy) {
		winner = h.agent
	} else if err != nil {
		t.Fatal(err)
	}
	select {
	case <-h.replay.paused:
	case <-time.After(5 * time.Second):
		t.Fatal("stream did not start")
	}
	if h.replay.Body(0)["model"] != winner.Model || h.engine.busy(winner.ID) != 1 {
		t.Fatal("request and busy count chose different owners")
	}
	h.engine.Stop(s.ID)
	waitIdle(t, s)
}

func TestAgentChangeDuringDelete(t *testing.T) {
	h := newHarness(t)
	s := h.session(t)
	other := h.addAgent(t, "Other", h.url, "Beta-30B")
	// Keep deletion at its writer barrier until the competing choice returns.
	s.mu.Lock()
	s.saving = true
	s.mu.Unlock()
	finished := make(chan error, 1)
	go func() { finished <- h.engine.Delete(s.ID) }()
	var reserved bool
	for end := time.Now().Add(3 * time.Second); time.Now().Before(end); {
		h.engine.mu.Lock()
		reserved = h.engine.deleting[s.ID]
		h.engine.mu.Unlock()
		if reserved {
			break
		}
		time.Sleep(time.Millisecond)
	}
	var err error
	if reserved {
		err = h.engine.UseAgent(s.ID, other.ID)
	}
	s.mu.Lock()
	s.saving = false
	s.idle.Broadcast()
	s.mu.Unlock()
	if del := <-finished; del != nil {
		t.Fatal(del)
	}
	if !reserved || !errors.Is(err, ErrBusy) {
		t.Fatalf("choice during deletion: %v", err)
	}
	if _, err := h.engine.Open(s.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("deleted conversation reopened: %v", err)
	}
}

func TestAgentChangeRefusesChildAndCompaction(t *testing.T) {
	h := newHarness(t, "stream_summary.txt")
	s := h.session(t)
	other := h.addAgent(t, "Other", h.url, "Beta-30B")
	child := newSession(store.NewID(), h.project, other.ID, other.Model, s.Toolset)
	child.Parent = s.ID
	h.engine.save(child)
	if err := h.engine.UseAgent(child.ID, h.agent.ID); !errors.Is(err, ErrChildAgent) {
		t.Fatal("changed a subagent")
	}
	doc, err := h.store.Load(child.ID)
	if err != nil || doc.Agent != other.ID {
		t.Fatal("lost the assigned subagent", err)
	}
	s.mu.Lock()
	s.appendEntry(store.Entry{Kind: "user", Role: "user", Content: earlierWork, InContext: true})
	s.mu.Unlock()
	release := h.replay.hold(s.Model)
	defer release()
	if err := h.engine.Compact(s.ID); err != nil {
		t.Fatal(err)
	}
	if err := h.engine.UseAgent(s.ID, other.ID); !errors.Is(err, ErrBusy) {
		t.Fatalf("choice during compaction: %v", err)
	}
	release()
	waitIdle(t, s)
}

func TestMediaUsesConversationEndpoint(t *testing.T) {
	h := newHarness(t, "stream_plain.txt")
	s := h.session(t)
	h.replay.Basalt = basaltDocs
	other := h.addAgent(t, "Documents", h.url, "Beta-30B")
	if _, _, err := h.cfg.UpdateAgent(other.ID, func(a *config.Agent) { a.Protocol = config.ProtocolBasalt }); err != nil {
		t.Fatal(err)
	}
	if err := h.engine.UseAgent(s.ID, other.ID); err != nil {
		t.Fatal(err)
	}
	pdf := writeFile(t, "note.pdf", []byte("%PDF-1.7\nbody"))
	if _, err := h.engine.Send(s.ID, "Read", []string{pdf}); err != nil {
		t.Fatal(err)
	}
	waitIdle(t, s)
	body := h.replay.Body(0)
	parts := userParts(t, body)
	if body["model"] != other.Model || len(parts) != 2 || parts[1]["type"] != "file" {
		t.Fatal("document did not reach the chosen endpoint")
	}
}

func TestFailedReplacementDoesNotStartTurn(t *testing.T) {
	h := newHarness(t)
	s := h.session(t)
	other := h.addAgent(t, "Other", h.url, "Beta-30B")
	if err := h.engine.UseAgent(s.ID, other.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := h.cfg.RemoveAgent(other.ID); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(h.paths.Sessions, s.ID+".json")
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := h.engine.Send(s.ID, "Next", nil); err == nil {
		t.Fatal("accepted a replacement that could not be saved")
	}
	doc, state, _, _ := s.Snapshot()
	if state != StateIdle || doc.Agent != other.ID || len(doc.Entries) != 0 || h.replay.Count() != 0 {
		t.Fatal("failed replacement changed the session")
	}
}

func TestUnavailableConversationAgent(t *testing.T) {
	for _, disabled := range []bool{false, true} {
		name, want := "removed", ErrAssignedAgentGone
		if disabled {
			name, want = "disabled", ErrAgentOff
		}
		t.Run(name, func(t *testing.T) {
			h := newHarness(t, "stream_summary.txt")
			s := h.session(t)
			other := h.addAgent(t, "Other", h.url, "Beta-30B")
			if err := h.engine.UseAgent(s.ID, other.ID); err != nil {
				t.Fatal(err)
			}
			if err := h.engine.SetEffort(s.ID, config.EffortHigh); err != nil {
				t.Fatal(err)
			}
			child := newSession(store.NewID(), h.project, other.ID, other.Model, s.Toolset)
			child.Parent = s.ID
			h.engine.save(child)
			var err error
			if disabled {
				_, _, err = h.cfg.UpdateAgent(other.ID, func(a *config.Agent) { a.Enabled = false })
			} else {
				_, err = h.cfg.RemoveAgent(other.ID)
			}
			if err != nil {
				t.Fatal(err)
			}
			if _, _, err := h.engine.DraftCommit(t.Context(), s.ID, "diff", nil); !errors.Is(err, want) {
				t.Fatalf("draft returned %v, want %v", err, want)
			}
			call := llm.ToolCall{Function: llm.FunctionCall{Arguments: `{"to":"` + child.ID + `","text":"Continue"}`}}
			if _, err := h.engine.sendMessage(s, call); !errors.Is(err, want) {
				t.Fatalf("message to child returned %v, want %v", err, want)
			}
			if err := h.engine.Compact(s.ID); !errors.Is(err, ErrTooShort) {
				t.Fatal(err)
			}
			doc, err := h.store.Load(s.ID)
			if err != nil || doc.Agent != other.ID {
				t.Fatal("failed admission replaced the agent", err)
			}
			s.mu.Lock()
			s.appendEntry(store.Entry{Kind: "user", Content: earlierWork, InContext: true})
			s.mu.Unlock()
			release := h.replay.hold(h.agent.Model)
			defer release()
			if err := h.engine.Compact(s.ID); err != nil {
				t.Fatal(err)
			}
			s.mu.Lock()
			effort := s.turnAgent.Effort
			s.mu.Unlock()
			if effort != h.agent.Effort {
				t.Fatalf("replacement effort = %v, want %v", effort, h.agent.Effort)
			}
			release()
			waitIdle(t, s)
			doc, err = h.store.Load(s.ID)
			if err != nil || doc.Agent != h.agent.ID || doc.Effort != "" || doc.Compactions != 1 {
				t.Fatal("compaction did not persist the replacement", err)
			}
			got := h.replay.Body(0)
			if got["model"] != h.agent.Model {
				t.Fatalf("compaction used %v", got["model"])
			}
		})
	}
}

type heldSnapshot struct {
	started chan struct{}
	resume  chan struct{}
}

func (w heldSnapshot) MarshalJSON() ([]byte, error) {
	close(w.started)
	<-w.resume
	return []byte("true"), nil
}

func TestBackgroundSnapshotCannotRestorePreviousAgent(t *testing.T) {
	h := newHarness(t)
	s := h.session(t)
	other := h.addAgent(t, "Other", h.url, "Beta-30B")
	hold := heldSnapshot{make(chan struct{}), make(chan struct{})}
	resume := sync.OnceFunc(func() { close(hold.resume) })
	defer resume()
	s.mu.Lock()
	s.appendEntry(store.Entry{Kind: "status", Meta: map[string]any{"hold": hold}})
	s.mu.Unlock()
	h.engine.saveSoon(s)
	select {
	case <-hold.started:
	case <-time.After(3 * time.Second):
		t.Fatal("writer did not take its snapshot")
	}
	s.mu.Lock()
	delete(s.Entries[len(s.Entries)-1].Meta, "hold")
	s.mu.Unlock()
	done := make(chan error, 1)
	go func() { done <- h.engine.UseAgent(s.ID, other.ID) }()
	// Wait until the choice holds the session lock with the old snapshot still in flight.
	deadline := time.Now().Add(3 * time.Second)
	for s.mu.TryLock() {
		s.mu.Unlock()
		select {
		case err := <-done:
			t.Fatalf("choice returned before the previous write finished: %v", err)
		default:
		}
		if time.Now().After(deadline) {
			t.Fatal("choice did not reach the writer")
		}
		time.Sleep(time.Millisecond)
	}
	resume()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	doc, err := h.store.Load(s.ID)
	if err != nil || doc.Agent != other.ID {
		t.Fatal("older snapshot replaced the accepted choice", err)
	}
}

func TestForgetDuringStreaming(t *testing.T) {
	h := newHarness(t, "stream_hold_usage.txt")
	s := h.session(t)
	if _, err := h.engine.Send(s.ID, "Start", nil); err != nil {
		t.Fatal(err)
	}
	select {
	case <-h.replay.paused:
	case <-time.After(3 * time.Second):
		t.Fatal("stream did not start")
	}
	h.engine.Forget(h.agent.ID)
	s.mu.Lock()
	kept := s.prepared && s.NCtx > 0
	s.mu.Unlock()
	if !kept {
		t.Fatal("running turn lost its model information")
	}
	if _, err := h.engine.Stop(s.ID); err != nil {
		t.Fatal(err)
	}
	waitIdle(t, s)
	s.mu.Lock()
	defer s.mu.Unlock()
	h.engine.waitSavedLocked(s)
	if s.prepared || s.NCtx != 0 || s.forgetAfterTurn {
		t.Fatal("finished turn kept stale model information")
	}
}

func TestUnsupportedMediaIsRefusedBeforeCopy(t *testing.T) {
	h := newHarness(t)
	s := h.session(t)
	if err := os.Remove(h.paths.Files); err != nil {
		t.Fatal(err)
	}
	pdf := writeFile(t, "note.pdf", []byte("%PDF-1.7\nbody"))
	if _, err := h.engine.Send(s.ID, "Read", []string{pdf}); err == nil || !strings.Contains(err.Error(), "does not read documents") {
		t.Fatalf("expected a model refusal before accessing the file store, got %v", err)
	}
}

func TestMediaProbeRechecksEditedAddress(t *testing.T) {
	h := newHarness(t)
	s := h.session(t)
	first := newReplay(t)
	first.Basalt = basaltDocs
	asked, release := make(chan struct{}), make(chan struct{})
	end := sync.OnceFunc(func() { close(release) })
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(asked)
		<-release
		first.serveProps(w, "props-model.json")
	}))
	defer server.Close()
	defer end()
	h.setAgent(t, func(a *config.Agent) { a.Protocol, a.URL = config.ProtocolBasalt, server.URL })
	pdf := writeFile(t, "note.pdf", []byte("%PDF-1.7\nbody"))
	done := make(chan error, 1)
	go func() { _, err := h.engine.Send(s.ID, "Read", []string{pdf}); done <- err }()
	select {
	case <-asked:
	case <-time.After(3 * time.Second):
		t.Fatal("media probe did not reach the old address")
	}
	h.setAgent(t, func(a *config.Agent) { a.URL = h.url })
	end()
	if err := <-done; err == nil || !strings.Contains(err.Error(), "does not read documents") {
		t.Fatalf("the new address should refuse the document, got %v", err)
	}
	copies, err := os.ReadDir(h.paths.Files)
	if err != nil || len(copies) != 0 {
		t.Fatal("refused message left a copied file", err)
	}
}
