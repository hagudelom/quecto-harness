package tools

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// In a project that holds the scratch folders, grep and read reach the
// conversation's own scratch folder and none of the others.
func TestToolsStayOutOfOtherScratchFolders(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "scratch-workspaces")
	own := filepath.Join(root, "scratch-2026-11-27-aaaaaa")
	other := filepath.Join(root, "scratch-2026-11-27-bbbbbb")
	for _, d := range []string{own, other} {
		os.MkdirAll(d, 0o700)
	}
	os.WriteFile(filepath.Join(own, "mine.txt"), []byte("needle mine\n"), 0o600)
	os.WriteFile(filepath.Join(other, "theirs.txt"), []byte("needle theirs\n"), 0o600)
	r := testRoot(t, base)
	r.FenceOff(Fence{Root: root, Own: []string{own}})

	res, err := r.Find(context.Background(), json.RawMessage(`{"text":"needle"}`))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(res.Output, "mine.txt") || strings.Contains(res.Output, "theirs") {
		t.Errorf("grep = %q, want the own folder only", res.Output)
	}
	if _, err := r.ReadFile(context.Background(), json.RawMessage(`{"path":"scratch-workspaces/scratch-2026-11-27-bbbbbb/theirs.txt"}`)); err == nil {
		t.Error("a read of another conversation's folder was allowed")
	}
	if _, err := r.ReadFile(context.Background(), json.RawMessage(`{"path":"scratch-workspaces/scratch-2026-11-27-aaaaaa/mine.txt"}`)); err != nil {
		t.Errorf("a read of the own folder = %v", err)
	}
}
