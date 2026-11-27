package agent

import (
	"errors"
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

func TestKeptNamesAReplacementFolder(t *testing.T) {
	for _, moved := range []bool{false, true} {
		h := scratchHarness(t)
		s, err := h.engine.CreateScratch()
		if err != nil {
			t.Fatal(err)
		}
		dir, _ := s.Where()
		if moved {
			runner, err := tools.NewRunner(dir, h.cfg.Config())
			if err != nil {
				t.Fatal(err)
			}
			if _, err := h.engine.changeDirectory(s, runner, moveCall(h.project), h.project); err != nil {
				t.Fatal(err)
			}
			h.engine.applyMove(s)
		}
		if err := os.Rename(dir, dir+".original"); err != nil {
			t.Fatal(err)
		}
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
		old := time.Unix(1, 0)
		if err := os.Chtimes(dir, old, old); err != nil {
			t.Fatal(err)
		}
		if got, err := h.engine.Kept(s.ID); err != nil || got != dir {
			t.Errorf("Moved %t: kept = %q, %v; want %q", moved, got, err, dir)
		}
	}
}

// A delete and a sweep reach the scratch folders through one ledger, so a
// removal by one excludes the other.
func TestOneLedgerServesEveryRemoval(t *testing.T) {
	h := scratchHarness(t)
	if h.engine.scratchLedger() != h.engine.scratchLedger() {
		t.Error("each call made a new ledger")
	}
}

// A delete told a scratch folder stays keeps it. When its owner record is
// missing as the person is asked and back by the delete, the delete is
// refused rather than remove the folder it promised to keep.
func TestADeleteKeepsTheFolderItWasToldStays(t *testing.T) {
	h := scratchHarness(t)
	t.Cleanup(func() { os.RemoveAll(h.paths.Scratch) })
	owners := filepath.Join(h.paths.Home, "scratch-owners")
	for _, restored := range []bool{true, false} {
		s, err := h.engine.CreateScratch()
		if err != nil {
			t.Fatal(err)
		}
		dir, _ := s.Where()
		writeText(t, filepath.Join(dir, "doc.txt"), "the only copy")
		owner := filepath.Join(owners, filepath.Base(dir)+".owner.json")
		record, _ := os.ReadFile(owner)
		os.Remove(owner)
		told, err := h.engine.Kept(s.ID)
		if err != nil || told != dir {
			t.Fatalf("kept = %q, %v, want %s", told, err, dir)
		}
		if restored {
			os.WriteFile(owner, record, 0o600)
			if err := h.engine.DeleteKeeping(s.ID, told); !errors.Is(err, ErrKeptChanged) {
				t.Errorf("restored: delete = %v, want ErrKeptChanged", err)
			}
		} else if err := h.engine.DeleteKeeping(s.ID, told); err != nil {
			t.Fatal(err)
		}
		h.engine.sweepOnce(time.Now().AddDate(1, 0, 0))
		if _, err := os.Stat(filepath.Join(dir, "doc.txt")); err != nil {
			t.Errorf("restored %t: the folder the delete was told stays went: %v", restored, err)
		}
	}
}
