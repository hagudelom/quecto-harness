package agent

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jesdga95/quecto-harness/internal/tools"
)

// Kept names the folder a delete leaves on disk: a scratch folder with no
// owner record, and one a full copy came from that changed after the copy.
// A scratch folder its owner record allows to go is not named.
func TestKeptNamesTheFolderADeleteLeaves(t *testing.T) {
	h := scratchHarness(t)
	t.Cleanup(func() { os.RemoveAll(h.paths.Scratch) })
	owned, err := h.engine.CreateScratch()
	if err != nil {
		t.Fatal(err)
	}
	if got, err := h.engine.Kept(owned.ID); err != nil || got != "" {
		t.Errorf("an owned folder: kept = %q, %v, want none", got, err)
	}

	old, _ := h.engine.CreateScratch()
	oldDir, _ := old.Where()
	os.Remove(filepath.Join(h.paths.Home, "scratch-owners", filepath.Base(oldDir)+".owner.json"))
	if got, _ := h.engine.Kept(old.ID); got != oldDir {
		t.Errorf("a folder with no owner record: kept = %q, want %q", got, oldDir)
	}

	moved, _ := h.engine.CreateScratch()
	src, _ := moved.Where()
	writeText(t, filepath.Join(src, "note.txt"), "one")
	runner, _ := tools.NewRunner(src, h.cfg.Config())
	if _, err := h.engine.changeDirectory(moved, runner, moveCall(h.project), h.project); err != nil {
		t.Fatal(err)
	}
	h.engine.applyMove(moved)
	if got, _ := h.engine.Kept(moved.ID); got != "" {
		t.Errorf("a full copy: kept = %q, want none", got)
	}
	later := time.Now().Add(time.Hour)
	writeText(t, filepath.Join(src, "late.txt"), "two")
	os.Chtimes(filepath.Join(src, "late.txt"), later, later)
	if got, _ := h.engine.Kept(moved.ID); got != src {
		t.Errorf("a full copy that changed: kept = %q, want %q", got, src)
	}
}
