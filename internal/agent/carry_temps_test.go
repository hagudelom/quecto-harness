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

// cutOffCopy leaves what a copy cut short by a crash leaves: a conversation
// moved out of its scratch folder with the copy still due, a temporary file
// and a half-written one in the project, both on the copy's list.
func cutOffCopy(t *testing.T, h *harness) (s *Session, dir string, left []string) {
	t.Helper()
	s, err := h.engine.CreateScratch()
	if err != nil {
		t.Fatal(err)
	}
	dir, _ = s.Where()
	writeText(t, filepath.Join(dir, "new.txt"), "new")
	fromInfo, _ := os.Stat(dir)
	toInfo, _ := os.Stat(h.project)
	s.mu.Lock()
	s.Project, s.Scratch, s.LeftIn, s.CarryTo = h.project, false, dir, h.project
	s.LeftInID, s.CarryToID = store.FileID(fromInfo), store.FileID(toInfo)
	s.mu.Unlock()
	h.engine.save(s)

	var lines []byte
	for _, e := range []struct {
		name, text string
		partial    bool
	}{{".carry-0123456789ab", "ne", false}, {"new.txt", "ne", true}} {
		path := filepath.Join(h.project, e.name)
		writeText(t, path, e.text)
		info, _ := os.Lstat(path)
		line, _ := json.Marshal(map[string]any{"name": e.name, "id": store.FileID(info), "partial": e.partial})
		lines = append(append(lines, line...), '\n')
		left = append(left, path)
	}
	temps := h.engine.scratchLedger().Temps(dir)
	os.MkdirAll(filepath.Dir(temps), 0o700)
	if err := os.WriteFile(temps, lines, 0o600); err != nil {
		t.Fatal(err)
	}
	return s, dir, left
}

// Deleting the conversation before the copy runs again removes what the copy
// cut short left in the project, and its list.
func TestADeleteAfterACutOffCopyLeavesNothingInTheProject(t *testing.T) {
	h := scratchHarness(t)
	s, dir, left := cutOffCopy(t, h)
	mine := filepath.Join(h.project, ".carry-x")
	writeText(t, mine, "a person's file")
	e := h.reopen(t)
	if err := e.Delete(s.ID); err != nil {
		t.Fatal(err)
	}
	for _, path := range left {
		if _, err := os.Lstat(path); !os.IsNotExist(err) {
			t.Errorf("%s is still in the project: %v", filepath.Base(path), err)
		}
	}
	if _, err := os.Lstat(mine); err != nil {
		t.Errorf("a person's own file was removed: %v", err)
	}
	if _, err := os.Stat(e.scratchLedger().Temps(dir)); !os.IsNotExist(err) {
		t.Errorf("the list of the cut-off copy outlived the conversation: %v", err)
	}
}

// A copy that finds its folder gone still removes the temporary file an
// earlier try left. The half-written file stays, since nothing is left to
// check it against.
func TestACopyThatFindsItsFolderGoneClearsItsTemporaryFile(t *testing.T) {
	h := scratchHarness(t)
	s, dir, left := cutOffCopy(t, h)
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	e := h.reopen(t)
	r, err := e.Get(s.ID)
	if err != nil {
		t.Fatal(err)
	}
	e.applyMove(r)
	if _, err := os.Lstat(left[0]); !os.IsNotExist(err) {
		t.Errorf("the temporary file is still in the project: %v", err)
	}
	if _, err := os.Lstat(left[1]); err != nil {
		t.Errorf("a file that could not be checked was removed: %v", err)
	}
	if r.Carried == nil || !r.Carried.Gone || r.Carried.Interrupted != 1 {
		t.Errorf("carried = %+v, want the folder gone and one file kept", r.Carried)
	}
	if _, err := os.Stat(e.scratchLedger().Temps(dir)); !os.IsNotExist(err) {
		t.Errorf("the list outlived the copy: %v", err)
	}
}
