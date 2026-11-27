package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"

	"github.com/jesdga95/quecto-harness/internal/config"
)

func sameTranscript(a, b os.FileInfo) bool {
	return a != nil && b != nil && a.Mode().IsRegular() && a.Mode() == b.Mode() && os.SameFile(a, b) && a.Size() == b.Size() && a.ModTime().Equal(b.ModTime()) && sameChangeTime(a, b)
}

func (s *Sessions) checkTranscript(id string) error {
	lock := s.lockFor(id)
	lock.Lock()
	defer lock.Unlock()
	path := s.path(id)
	before, _ := os.Stat(path)
	s.mu.RLock()
	previous := s.index[id]
	s.mu.RUnlock()
	if sameTranscript(previous.checked, before) {
		return nil
	}
	summary, err := s.readSummary(id, before)
	if err != nil {
		s.mu.Lock()
		if errors.Is(err, ErrUnreadable) && previous.ID != "" {
			previous.unreadable = true
			previous.checked = nil
			s.index[id] = previous
		} else if errors.Is(err, ErrNotFound) {
			delete(s.index, id)
		}
		s.mu.Unlock()
		return err
	}
	if err := s.relate(&Session{ID: id, Parent: summary.Parent, Project: summary.Project}); err != nil {
		return err
	}
	s.mu.Lock()
	s.index[id] = summary
	s.mu.Unlock()
	return nil
}

func (s *Sessions) readSummary(id string, before os.FileInfo) (Summary, error) {
	if before == nil {
		before, _ = os.Stat(s.path(id))
	}
	sess, size, err := s.readSession(id)
	if err != nil {
		return Summary{}, err
	}
	summary := summarise(sess, size)
	after, _ := os.Stat(s.path(id))
	if sameTranscript(before, after) {
		summary.checked = after
	}
	return summary, nil
}

type failedRemoval struct {
	ID string `json:"id"`
	relation
}

// A failed output removal carries its own order if both ledger copies are lost.
// Output without an order stays available for manual recovery.
func (s *Sessions) recordFailedRemoval(id string) error {
	s.ledMu.Lock()
	r, ok := s.led.Cleanup[id]
	s.ledMu.Unlock()
	if !ok {
		return errors.New("missing cleanup order")
	}
	data, err := json.Marshal(failedRemoval{id, r})
	if err != nil {
		return err
	}
	return config.WriteAtomic(filepath.Join(s.dir, id+".cleanup"), data, 0600)
}

func (s *Sessions) clearFailedRemoval(id string) error {
	err := os.Remove(filepath.Join(s.dir, id+".cleanup"))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("remove the failed cleanup order for %s: %w", id, err)
	}
	return nil
}

func (s *Sessions) recoverFailedRemovals(entries []os.DirEntry) ledger {
	var l ledger
	for _, entry := range entries {
		id, ok := strings.CutSuffix(entry.Name(), ".cleanup")
		if !ok || !ValidID(id) || !entry.Type().IsRegular() {
			continue
		}
		data, err := readRecord(filepath.Join(s.dir, entry.Name()))
		if err != nil {
			log.Printf("Read %s: %v: check its saved output in Settings > Projects", entry.Name(), err)
			continue
		}
		var r failedRemoval
		if err := json.Unmarshal(data, &r); err != nil || r.ID != id || (r.Parent != "" && !ValidID(r.Parent)) {
			continue
		}
		if l.Cleanup == nil {
			l.Cleanup = map[string]relation{}
		}
		l.Cleanup[id] = r.relation
	}
	return l
}

// An empty primary can be a cancellation. Only a matching failure marker
// confirms a backup order. Keep the original backup for manual recovery.
func (s *Sessions) reconcileEmptyLedger(path string, entries []os.DirEntry) error {
	backup := path + ".backup"
	l, err := readLedgerCopy(backup)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if len(l.Cleanup) == 0 && len(l.Parents) == 0 && l.Archiving == "" {
		return nil
	}
	data, err := readRecord(backup)
	if err != nil {
		return fmt.Errorf("Read backup %s: %w", backup, err)
	}
	saved, err := numberedName(backup + ".divergent")
	if err != nil {
		return err
	}
	if err := config.WriteAtomic(saved, data, 0600); err != nil {
		return fmt.Errorf("Preserve backup %s: %w", backup, err)
	}
	s.led.Archiving = l.Archiving
	for id, marker := range s.recoverFailedRemovals(entries).Cleanup {
		if rel, ok := l.Cleanup[id]; ok && rel == marker {
			if s.led.Cleanup == nil {
				s.led.Cleanup = map[string]relation{}
			}
			s.led.Cleanup[id] = rel
		}
	}
	return nil
}

// RecoveryItem names one retained artifact or a readable run whose launcher is gone.
type RecoveryItem struct {
	Name string `json:"name"`
	ID   string `json:"id"`
	Kind string `json:"kind"`
}

func retainedItem(name string) (RecoveryItem, bool) {
	if match := archivePattern.FindStringSubmatch(name); match != nil {
		return RecoveryItem{name, match[1], "archive"}, true
	}
	if id, ok := strings.CutSuffix(name, ".files"); ok && ValidID(id) {
		return RecoveryItem{name, id, "output"}, true
	}
	return RecoveryItem{}, false
}

func (s *Sessions) RecoveryItems() ([]RecoveryItem, error) {
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		return nil, err
	}
	present := make(map[string]bool, len(entries))
	for _, entry := range entries {
		present[entry.Name()] = true
	}
	items := []RecoveryItem{}
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, entry := range entries {
		name := entry.Name()
		if item, ok := retainedItem(name); ok {
			if item.Kind == "archive" || !present[item.ID+".json"] {
				items = append(items, item)
			}
			continue
		}
		id, ok := strings.CutSuffix(name, ".json")
		if !ok {
			continue
		}
		if run := s.index[id]; !run.unreadable && run.Parent != "" && !present[run.Parent+".json"] {
			items = append(items, RecoveryItem{name, id, "run"})
		}
	}
	return items, nil
}

// DeleteRetained removes only the named artifact. A current transcript always
// keeps the output shared with its archived copies.
func (s *Sessions) DeleteRetained(name string) error {
	item, ok := retainedItem(name)
	if !ok {
		return ErrNotFound
	}
	lock := s.lockFor(item.ID)
	lock.Lock()
	defer lock.Unlock()
	path := filepath.Join(s.dir, name)
	if _, err := os.Lstat(path); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			if item.Kind == "archive" {
				return errors.New("The archive has changed: refresh the list before deleting it")
			}
			return ErrNotFound
		}
		return fmt.Errorf("Check %s: verify access to the sessions folder: %w", name, err)
	}
	if item.Kind == "archive" {
		if err := os.RemoveAll(path); err != nil {
			return fmt.Errorf("Delete %s: check its permissions and retry: %w", name, err)
		}
		return nil
	}
	if _, err := os.Lstat(s.path(item.ID)); !errors.Is(err, os.ErrNotExist) {
		if err != nil {
			return fmt.Errorf("Check session %s: verify access to the sessions folder: %w", item.ID, err)
		}
		return fmt.Errorf("Session %s has a transcript again: check transcripts before deleting its output", item.ID)
	}
	if err := s.markPending(item.ID); err != nil {
		return fmt.Errorf("Record removal of %s: %w", name, err)
	}
	return s.removeOutput(item.ID)
}
