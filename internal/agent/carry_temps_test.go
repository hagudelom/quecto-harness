package agent

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/jesdga95/quecto-harness/internal/store"
)

// A copy cut off by a restart left a temporary file in the project. The copy
// that finishes after the restart removes it, and leaves a person's own file
// whose name has the same shape.
func TestACopyCutOffLeavesNoTemporaryFile(t *testing.T) {
	h := scratchHarness(t)
	s, err := h.engine.CreateScratch()
	if err != nil {
		t.Fatal(err)
	}
	dir, _ := s.Where()
	writeText(t, filepath.Join(dir, "new.txt"), "new")
	fromInfo, _ := os.Stat(dir)
	toInfo, _ := os.Stat(h.project)
	s.mu.Lock()
	s.Project, s.Scratch, s.LeftIn, s.CarryTo = h.project, false, dir, h.project
	s.LeftInID, s.CarryToID = store.FileID(fromInfo), store.FileID(toInfo)
	s.mu.Unlock()
	h.engine.save(s)

	left := filepath.Join(h.project, ".carry-0123456789ab")
	writeText(t, left, "ne")
	mine := filepath.Join(h.project, ".carry-x")
	writeText(t, mine, "a person's file")
	info, _ := os.Lstat(left)
	line, _ := json.Marshal(map[string]string{"name": ".carry-0123456789ab", "id": store.FileID(info)})
	temps := h.engine.scratchLedger().Temps(dir)
	os.MkdirAll(filepath.Dir(temps), 0o700)
	if err := os.WriteFile(temps, append(line, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}

	e := h.reopen(t)
	r, err := e.Get(s.ID)
	if err != nil {
		t.Fatal(err)
	}
	e.applyMove(r)
	if _, err := os.Lstat(left); !os.IsNotExist(err) {
		t.Errorf("the temporary file of the cut-off copy is still there: %v", err)
	}
	if _, err := os.Lstat(mine); err != nil {
		t.Errorf("a person's own file was removed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(h.project, "new.txt")); err != nil {
		t.Errorf("the file was not copied: %v", err)
	}
}
