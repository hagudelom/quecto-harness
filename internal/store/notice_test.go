package store

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// deletedOrder makes a scratch folder in root holding a note and orders it
// removed as if its conversation was deleted at at.
func deletedOrder(t *testing.T, l *ScratchLedger, root string, at time.Time) string {
	t.Helper()
	dir, err := MintScratch(root, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(dir, "note"), "work")
	info, err := os.Lstat(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := l.Own(dir, "s1", info); err != nil {
		t.Fatal(err)
	}
	if err := l.Order(dir, "s1", RemoveDeleted, "", at); err != nil {
		t.Fatal(err)
	}
	return dir
}

func onlyNotice(t *testing.T, l *ScratchLedger) TrashFailure {
	t.Helper()
	listed, err := l.TrashFailures()
	if err != nil || len(listed) != 1 {
		t.Fatalf("Storage = %v, %v", listed, err)
	}
	return listed[0]
}

// A folder whose copy in the project was edited after a full copy stays, and
// is named with the reason for as long as its order waits.
func TestAFolderWhoseCopyWasEditedIsNamed(t *testing.T) {
	useTrash(t)
	root, dst := t.TempDir(), t.TempDir()
	l := NewScratchLedger(t.TempDir(), root, "store")
	dir := ownedOrder(t, l, root, dst, map[string]string{"note": "original"})
	writeFile(t, filepath.Join(dst, "note"), "edited in the project")
	for _, years := range []int{1, 2} {
		if moved := l.Sweep(nil, time.Now().AddDate(years, 0, 0)); len(moved) != 0 {
			t.Fatalf("Moved %v", moved)
		}
		notice := onlyNotice(t, l)
		if notice.Path != dir || !notice.Waiting || notice.Kept || !strings.Contains(notice.Reason, "no longer matches") {
			t.Fatalf("Notice = %+v", notice)
		}
	}
	if _, err := os.Stat(l.orderPath(dir)); err != nil {
		t.Fatalf("The order did not wait: %v", err)
	}
}

// A folder kept for a change is named with what the change came after, and
// once it is deleted by hand the sweep drops its records.
func TestAFolderKeptForAChangeIsForgottenOnceDeleted(t *testing.T) {
	useTrash(t)
	root := t.TempDir()
	l := NewScratchLedger(t.TempDir(), root, "store")
	dir := deletedOrder(t, l, root, time.Now().Add(-time.Minute))
	writeFile(t, filepath.Join(dir, "later"), "written after the delete")
	l.Sweep(nil, time.Now().AddDate(1, 0, 0))
	if notice := onlyNotice(t, l); !notice.Kept || notice.Reason != "it changed after its conversation was deleted" {
		t.Fatalf("Notice = %+v", notice)
	}
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	l.Sweep(nil, time.Now().AddDate(1, 0, 0))
	for _, record := range []string{l.ownerPath(dir), l.orderPath(dir), l.failurePath(dir)} {
		if _, err := os.Lstat(record); !os.IsNotExist(err) {
			t.Errorf("%s outlived the folder: %v", record, err)
		}
	}
}

// A copy order takes the time its copy began, so a change is said to come
// after that.
func TestAChangeAfterACopyNamesTheCopy(t *testing.T) {
	useTrash(t)
	root, dst := t.TempDir(), t.TempDir()
	l := NewScratchLedger(t.TempDir(), root, "store")
	dir := ownedOrder(t, l, root, dst, map[string]string{"note": "original"})
	writeFile(t, filepath.Join(dir, "later"), "written after the copy")
	l.Sweep(nil, time.Now().AddDate(1, 0, 0))
	if notice := onlyNotice(t, l); !notice.Kept || notice.Reason != "it changed after the copy of its files began" {
		t.Fatalf("Notice = %+v", notice)
	}
}

// A retained folder whose owner record or order is removed by hand is no
// longer moved, and stays named as kept.
func TestARetainedFolderWithARecordRemovedStaysNamed(t *testing.T) {
	for _, removed := range []string{"owner", "order"} {
		t.Run(removed, func(t *testing.T) {
			home := t.TempDir()
			writeFile(t, filepath.Join(home, "x"), "")
			saved := TrashHome
			TrashHome = func() string { return filepath.Join(home, "x") }
			t.Cleanup(func() { TrashHome = saved })
			root := t.TempDir()
			l := NewScratchLedger(t.TempDir(), root, "store")
			dir := deletedOrder(t, l, root, time.Now().Add(time.Minute))
			if _, err := l.Remove(dir, time.Now()); RetainedFolder(err) == nil || RetainedFolder(err).Kept {
				t.Fatalf("Removal = %v", err)
			}
			record := l.ownerPath(dir)
			if removed == "order" {
				record = l.orderPath(dir)
			}
			if err := os.Remove(record); err != nil {
				t.Fatal(err)
			}
			if notice := onlyNotice(t, l); notice.Path != dir || !notice.Kept || !strings.Contains(notice.Reason, removed) {
				t.Fatalf("Notice = %+v", notice)
			}
		})
	}
}

// A settled notice whose order cannot be withdrawn is listed while that order
// stands, naming it as the record to remove.
func TestAKeptNoticeShowsTheOrderThatHoldsIt(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("Needs chflags to lock the order")
	}
	useTrash(t)
	root := t.TempDir()
	l := NewScratchLedger(t.TempDir(), root, "store")
	dir := deletedOrder(t, l, root, time.Now().Add(-time.Minute))
	if out, err := exec.Command("chflags", "uchg", l.orderPath(dir)).CombinedOutput(); err != nil {
		t.Skipf("Cannot lock the order: %s", out)
	}
	t.Cleanup(func() { exec.Command("chflags", "nouchg", l.orderPath(dir)).Run() })
	writeFile(t, filepath.Join(dir, "later"), "written after the delete")
	l.Sweep(nil, time.Now().AddDate(1, 0, 0))
	notice := onlyNotice(t, l)
	if !notice.Kept || notice.Record != l.orderPath(dir) || !strings.Contains(notice.Reason, "could not be withdrawn") {
		t.Fatalf("Notice = %+v", notice)
	}
}

// A folder moved to the trash is not listed as waiting for a check when its
// order cannot be withdrawn afterwards.
func TestAConfirmedMoveIsNotListedWhenItsOrderStays(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("Needs chflags to lock the order")
	}
	useTrash(t)
	root := t.TempDir()
	l := NewScratchLedger(t.TempDir(), root, "store")
	dir := deletedOrder(t, l, root, time.Now().Add(time.Minute))
	if out, err := exec.Command("chflags", "uchg", l.orderPath(dir)).CombinedOutput(); err != nil {
		t.Skipf("Cannot lock the order: %s", out)
	}
	t.Cleanup(func() { exec.Command("chflags", "nouchg", l.orderPath(dir)).Run() })
	trash, err := l.Remove(dir, time.Now())
	if err != nil || trash == "" || l.Trash(dir) != trash {
		t.Fatalf("Removal = %s, %v", trash, err)
	}
	if listed, err := l.TrashFailures(); err != nil || len(listed) != 0 {
		t.Fatalf("Storage = %+v, %v", listed, err)
	}
}
