package store

import (
	"os"
	"syscall"
	"testing"
	"time"
)

func TestARefusedArchiveKeepsTheDeletionOrder(t *testing.T) {
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	sess := sample(NewID(), time.Now())
	sess.Parent = NewID()
	if err := st.Save(sess); err != nil {
		t.Fatal(err)
	}
	if err := st.markPending(sess.ID); err != nil {
		t.Fatal(err)
	}
	path := st.path(sess.ID)
	if err := os.WriteFile(path, []byte("{broken"), 0600); err != nil {
		t.Fatal(err)
	}
	const immutable = 2 // UF_IMMUTABLE
	if err := syscall.Chflags(path, immutable); err != nil {
		t.Skipf("Cannot mark the transcript immutable: %v", err)
	}
	t.Cleanup(func() { syscall.Chflags(path, 0) })
	if _, err := st.ArchiveUnreadable(sess.ID); err == nil {
		t.Fatal("Archived an immutable transcript")
	}
	reopened, err := Open(st.dir)
	if err != nil {
		t.Fatal(err)
	}
	if !st.Pending(sess.ID) || !reopened.Pending(sess.ID) || len(reopened.Family(sess.Parent)) != 1 {
		t.Fatal("The failed archive discarded the deletion order or launcher")
	}
}
