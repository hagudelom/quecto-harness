package agent

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jesdga95/quecto-harness/internal/config"
	"github.com/jesdga95/quecto-harness/internal/store"
)

func queuedFile(t *testing.T, h *harness, kind, path string, data []byte) store.Attachment {
	t.Helper()
	id, size, err := h.engine.files.PutBytes(data)
	if err != nil {
		t.Fatal(err)
	}
	return store.Attachment{Kind: kind, Path: path, File: id, Bytes: size}
}

func TestFlushSteerKeepsFilesDeliveredDuringProbe(t *testing.T) {
	for _, state := range []string{"running", "another queue", "edit during probe"} {
		t.Run(state, func(t *testing.T) {
			h := newHarness(t, "stream_plain.txt")
			s := h.session(t)
			asked, release := make(chan struct{}), make(chan struct{})
			resume := sync.OnceFunc(func() { close(release) })
			var probing atomic.Bool
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/props" && probing.CompareAndSwap(false, true) {
					close(asked)
					<-release
					h.replay.serveProps(w, "props-model.json")
					return
				}
				http.Redirect(w, r, h.url+r.URL.RequestURI(), http.StatusTemporaryRedirect)
			}))
			defer server.Close()
			defer resume()
			h.setAgent(t, func(a *config.Agent) { a.URL = server.URL })
			pdf := queuedFile(t, h, "document", "note.pdf", []byte("%PDF-1.7"))
			s.steers = []*Steer{{ID: "q1", Text: "Read the note", Attachments: []store.Attachment{pdf}}}
			if state == "edit during probe" {
				s.steers = append([]*Steer{{ID: "q0", Text: "Report"}}, s.steers...)
			}
			s.Named = true
			releaseChat := h.replay.hold(h.agent.Model)
			defer releaseChat()
			done := make(chan struct{})
			go func() {
				h.engine.flushSteer(s)
				close(done)
			}()
			select {
			case <-asked:
			case <-time.After(3 * time.Second):
				t.Fatal("the queue did not reach the media probe")
			}
			if state == "edit during probe" {
				_, token, err := h.engine.HoldSteer(s.ID, "q1", "")
				if err != nil {
					t.Fatal(err)
				}
				resume()
				<-done
				releaseChat()
				h.engine.wg.Wait()
				waitForEntry(t, s, "Report")
				if got := s.Steers(); len(got) != 1 || !got[0].Editing() || got[0].ID != "q1" {
					t.Fatalf("queue after probe = %+v", got)
				}
				if _, err := h.engine.files.Read(pdf.File); err != nil || len(h.rec.ofType("error")) != 0 {
					t.Fatal("the obsolete probe refused the reserved document")
				}
				if err := h.engine.EditSteer(s.ID, "q1", token, nil); err != nil {
					t.Fatal(err)
				}
				s.mu.Lock()
				h.engine.waitSavedLocked(s)
				s.mu.Unlock()
				return
			}
			if sent, err := h.engine.Send(s.ID, "Continue", nil); err != nil || sent.Queued {
				t.Fatalf("competing send = %+v, %v", sent, err)
			}
			if state == "another queue" {
				releaseChat()
				h.engine.wg.Wait()
				s.mu.Lock()
				s.steers = []*Steer{{ID: "q2", Text: "New report"}}
				s.mu.Unlock()
			}
			resume()
			<-done
			if data, err := h.engine.files.Read(pdf.File); err != nil || string(data) != "%PDF-1.7" {
				t.Fatalf("delivered document = %q, %v", data, err)
			}
			if got := h.rec.ofType("error"); len(got) > 0 {
				t.Fatalf("obsolete probe reported an error: %v", got)
			}
			releaseChat()
			h.engine.wg.Wait()
			// The new queue is looked at again rather than dropped: it is
			// still waiting or it started a turn of its own.
			if state == "another queue" {
				doc, _, _, _ := s.Snapshot()
				delivered := slices.ContainsFunc(doc.Entries, func(e store.Entry) bool { return e.Content == "New report" })
				if held := s.Steers(); !delivered && (len(held) != 1 || held[0].Text != "New report") {
					t.Fatal("the old probe discarded the new queue")
				}
			}
		})
	}
}

func TestFlushSteerRejectsOnlyUnsupportedMessages(t *testing.T) {
	h := newHarness(t, "stream_plain.txt")
	s := h.session(t)
	old := h.addAgent(t, "Previous", h.url, "Beta-30B")
	if err := h.engine.UseAgent(s.ID, old.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := h.cfg.RemoveAgent(old.ID); err != nil {
		t.Fatal(err)
	}
	pdf := queuedFile(t, h, "document", "note.pdf", []byte("%PDF-1.7"))
	image := queuedFile(t, h, "image", "photo.png", onePixelPNG())
	draft := queuedFile(t, h, "document", "draft.pdf", []byte("%PDF-1.7 draft"))
	s.steers = []*Steer{
		{ID: "q1", Text: "Report", From: sender{Name: "Worker", Session: "child"}},
		{ID: "q2", Text: "Read this", Attachments: []store.Attachment{pdf}},
		{ID: "q3", Text: "See the picture", Attachments: []store.Attachment{image}},
		{ID: "q4", Text: "Finished", From: sender{Name: "Background process"}},
		{ID: "q5", Text: "Draft", Attachments: []store.Attachment{draft}},
	}
	_, token, err := h.engine.HoldSteer(s.ID, "q5", "")
	if err != nil {
		t.Fatal(err)
	}
	h.engine.flushSteer(s)
	h.engine.wg.Wait()
	doc, err := h.store.Load(s.ID)
	if err != nil {
		t.Fatal(err)
	}
	var sent []store.Entry
	for _, entry := range doc.Entries {
		if entry.Kind == "user" {
			sent = append(sent, entry)
		}
	}
	if doc.Agent != h.agent.ID || len(sent) != 3 || sent[0].FromSession != "child" || sent[0].Content != "Report" ||
		sent[1].Content != "See the picture" || len(sent[1].Attachments) != 1 || sent[1].Attachments[0].File != image.File ||
		sent[2].From != "Background process" || sent[2].Content != "Finished" {
		t.Fatalf("messages on the replacement = %+v", sent)
	}
	if _, err := h.engine.files.Read(pdf.File); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("rejected copy still present: %v", err)
	}
	if _, err := h.engine.files.Read(image.File); err != nil {
		t.Fatal(err)
	}
	if got := h.rec.ofType("error"); len(got) != 1 || !strings.Contains(got[0].Fields["message"].(string), "note.pdf") {
		t.Fatalf("refusal = %v", got)
	}
	if _, err := h.engine.files.Read(draft.File); err != nil {
		t.Fatal(err)
	}
	if err := h.engine.EditSteer(s.ID, "q5", token, nil); err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	h.engine.waitSavedLocked(s)
	s.mu.Unlock()
	if _, err := h.engine.files.Read(draft.File); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("released document after refusal = %v", err)
	}
}

func TestFlushSteerSaveFailureReleasesQueue(t *testing.T) {
	h := newHarness(t)
	s := h.session(t)
	h.engine.save(s)
	h.setAgent(t, func(a *config.Agent) { a.Model = "Beta-30B" })
	file := queuedFile(t, h, "image", "photo.png", onePixelPNG())
	s.steers = []*Steer{{ID: "q1", Text: "Look", Attachments: []store.Attachment{file}}}

	path := filepath.Join(h.paths.Sessions, s.ID+".json")
	if err := os.Rename(path, path+".saved"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	h.engine.flushSteer(s)
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(path+".saved", path); err != nil {
		t.Fatal(err)
	}
	if s.State() != StateIdle || len(s.Steers()) > 0 || len(h.rec.ofType("error")) != 1 || h.replay.Count() != 0 {
		t.Fatal("a failed save must report the error and release the pending turn")
	}
	doc, _, _, _ := s.Snapshot()
	if len(doc.Entries) == 0 || doc.Entries[len(doc.Entries)-1].Content != h.rec.ofType("error")[0].Fields["message"] {
		t.Fatal("the queue refresh lost the save error")
	}
	if _, err := h.engine.files.Read(file.File); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("undelivered file was kept: %v", err)
	}
	if err := h.engine.Delete(s.ID); err != nil {
		t.Fatalf("delete after the save failure: %v", err)
	}
}
