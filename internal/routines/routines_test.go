package routines

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/jesdga95/quecto-harness/internal/config"
)

type fake struct {
	ran   int
	busy  bool
	names []string
	modes []config.Mode
	// started are the conversations begun, which survive a harness restart.
	started map[string]bool
	// unreadable makes every conversation fail to read.
	unreadable error
	// unsaved makes a start fail before it does anything.
	unsaved bool
}

func (f *fake) RunPromptAs(id, _, name, _ string, mode config.Mode) (string, error) {
	if f.unsaved {
		return "", NotStarted(os.ErrPermission)
	}
	if f.started[id] {
		return id, nil
	}
	if f.started == nil {
		f.started = map[string]bool{}
	}
	f.started[id] = true
	f.ran++
	f.names, f.modes = append(f.names, name), append(f.modes, mode)
	return id, nil
}
func (f *fake) Running(string) bool           { return f.busy }
func (f *fake) Began(id string) (bool, error) { return f.started[id], f.unreadable }

// A Friday, after nine.
var friday = time.Date(2026, 12, 4, 10, 0, 0, 0, time.Local)

func TestAfter(t *testing.T) {
	for _, tc := range []struct {
		r    Routine
		want string
	}{
		{Routine{Repeat: RepeatDaily, Time: "11:00"}, "2026-12-04 11:00"},
		{Routine{Repeat: RepeatDaily, Time: "09:00"}, "2026-12-05 09:00"},
		{Routine{Repeat: RepeatWeekdays, Time: "09:00"}, "2026-12-07 09:00"},
		{Routine{Repeat: RepeatWeekly, Day: time.Friday, Time: "09:00"}, "2026-12-11 09:00"},
		{Routine{Repeat: RepeatOnce, Date: "2026-12-24", Time: "08:00"}, "2026-12-24 08:00"},
		{Routine{Repeat: RepeatOnce, Date: "2026-12-01", Time: "08:00"}, ""},
	} {
		got := ""
		if next := tc.r.after(friday); !next.IsZero() {
			got = next.Format("2006-01-02 15:04")
		}
		if got != tc.want {
			t.Errorf("%+v = %q, want %q", tc.r, got, tc.want)
		}
	}
}

func TestRunDue(t *testing.T) {
	path := filepath.Join(t.TempDir(), "routines.json")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	now := friday
	s.now = func() time.Time { return now }
	base := Routine{Name: "n", Prompt: "p", Repeat: RepeatDaily, Time: "11:00", Enabled: true}
	kept, skipped := base, base
	kept.CatchUp = true
	for _, r := range []Routine{kept, skipped} {
		if _, err := s.Save(r); err != nil {
			t.Fatal(err)
		}
	}
	f := &fake{}
	s.runDue(f)
	if f.ran != 0 {
		t.Fatal("ran early")
	}
	// Three hours late: only the one that catches up runs, and once.
	now = friday.Add(4 * time.Hour)
	s.runDue(f)
	s.runDue(f)
	if f.ran != 1 {
		t.Fatalf("ran %d times", f.ran)
	}
	// A run still going is not overlapped.
	f.busy = true
	now = friday.Add(25 * time.Hour)
	s.runDue(f)
	again, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	runs := again.List()[0].Runs
	if f.ran != 2 || len(runs) != 2 || runs[0].Error == "" {
		t.Fatalf("ran %d, runs %+v", f.ran, runs)
	}
}

func TestCheck(t *testing.T) {
	r := Routine{Name: "n", Prompt: "p", Repeat: RepeatDaily, Time: "09:00", Mode: config.ModeFull}
	if err := r.Check(); err != nil {
		t.Fatalf("full auto was refused: %v", err)
	}
	r.Mode = "other"
	if r.Check() == nil {
		t.Fatal("an unknown mode was accepted")
	}
}

// A routine deleted, paused or moved to another time after it fell due is
// not started, and one edited otherwise starts as it stands.
func TestStartDueReadsTheRoutineAsItStands(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "routines.json"))
	if err != nil {
		t.Fatal(err)
	}
	now := friday
	s.now = func() time.Time { return now }
	for _, name := range []string{"kept", "deleted", "paused", "moved", "edited", "once"} {
		r := Routine{Name: name, Prompt: "p", Repeat: RepeatDaily, Time: "11:00", Mode: config.ModeFull, Enabled: true}
		if name == "once" {
			r.Repeat, r.Date = RepeatOnce, "2026-12-04"
		}
		if _, err := s.Save(r); err != nil {
			t.Fatal(err)
		}
	}
	now = friday.Add(time.Hour)
	due := s.moveOn()
	list := s.List()
	if err := s.Delete(list[1].ID); err != nil {
		t.Fatal(err)
	}
	// Each edit is saved from the copy a page loaded before the run fell due.
	paused, moved, edited, once := list[2], list[3], list[4], list[5]
	paused.Enabled = false
	moved.Time = "18:00"
	edited.Mode = config.ModeAsk
	once.Enabled = false
	for _, r := range []Routine{paused, moved, edited, once} {
		if _, err := s.Save(r); err != nil {
			t.Fatal(err)
		}
	}
	f := &fake{}
	s.startDue(due, f)
	if !slices.Equal(f.names, []string{"kept", "edited"}) || f.modes[1] != config.ModeAsk {
		t.Fatalf("started %v in %v", f.names, f.modes)
	}
}

// While a routine's last conversation is going, neither the schedule nor Run
// now starts another, however many runs were skipped since.
func TestABusyRoutineStartsNothing(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "routines.json"))
	if err != nil {
		t.Fatal(err)
	}
	now := friday
	s.now = func() time.Time { return now }
	r, err := s.Save(Routine{Name: "n", Prompt: "p", Repeat: RepeatDaily, Time: "11:00", Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	f := &fake{}
	now = friday.Add(time.Hour)
	s.runDue(f)
	f.busy = true
	for day := 1; day <= 2; day++ {
		now = friday.Add(time.Duration(day)*24*time.Hour + time.Hour)
		s.runDue(f)
	}
	for range maxRuns {
		if _, err := s.RunNow(r.ID, f); err != nil {
			t.Fatal(err)
		}
	}
	runs := s.List()[0].Runs
	if f.ran != 1 || len(runs) != maxRuns || runs[0].Error == "" {
		t.Fatalf("ran %d, runs %+v", f.ran, runs)
	}
}

// A run whose history cannot be written still holds the routine, and Run now
// says the write failed.
func TestAFailedWriteStillHoldsTheRoutine(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "routines.json"))
	if err != nil {
		t.Fatal(err)
	}
	r, err := s.Save(Routine{Name: "n", Prompt: "p", Repeat: RepeatDaily, Time: "11:00", Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	// Nothing can be renamed over a directory, whoever runs the test.
	s.path = t.TempDir()
	f := &fake{}
	if _, err := s.RunNow(r.ID, f); err == nil {
		t.Error("a run whose history was not written reported no error")
	}
	f.busy = true
	if run, _ := s.RunNow(r.ID, f); f.ran != 1 || run.Session != "" {
		t.Fatalf("ran %d, second run %+v", f.ran, run)
	}
}

// Turning catch up off drops a start that is due only because it catches up,
// and leaves one that is on time.
func TestTurningCatchUpOffDropsALateStart(t *testing.T) {
	for _, tc := range []struct {
		after time.Duration
		want  int
	}{{2 * time.Hour, 0}, {time.Hour, 1}} {
		s, err := Open(filepath.Join(t.TempDir(), "routines.json"))
		if err != nil {
			t.Fatal(err)
		}
		now := friday
		s.now = func() time.Time { return now }
		r, err := s.Save(Routine{Name: "n", Prompt: "p", Repeat: RepeatDaily, Time: "11:00", Enabled: true, CatchUp: true})
		if err != nil {
			t.Fatal(err)
		}
		now = friday.Add(tc.after)
		due := s.moveOn()
		r.CatchUp = false
		if _, err := s.Save(r); err != nil {
			t.Fatal(err)
		}
		f := &fake{}
		s.startDue(due, f)
		if f.ran != tc.want {
			t.Errorf("%s after 10:00: ran %d, want %d", tc.after, f.ran, tc.want)
		}
	}
}

// A zone that stops loading records its error and starts nothing, and the
// routine still finds its busy run once the zone loads again.
func TestAZoneErrorKeepsTheBusyRun(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "routines.json"))
	if err != nil {
		t.Fatal(err)
	}
	now := friday
	s.now = func() time.Time { return now }
	if _, err := s.Save(Routine{Name: "n", Prompt: "p", Repeat: RepeatDaily, Time: "11:00", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	f := &fake{busy: true}
	now = friday.Add(time.Hour)
	s.runDue(f)
	zone := s.list[0].Zone
	s.list[0].Zone = "Nowhere/Else"
	now = friday.Add(25 * time.Hour)
	s.runDue(f)
	s.runDue(f)
	if f.ran != 1 || s.list[0].Runs[0].Error != "No time zone is named Nowhere/Else" {
		t.Fatalf("ran %d, runs %+v", f.ran, s.list[0].Runs)
	}
	s.list[0].Zone = zone
	now = friday.Add(49 * time.Hour)
	s.runDue(f)
	if f.ran != 1 {
		t.Fatalf("ran %d times beside a busy run", f.ran)
	}
}

// A routine moved to another time zone after it fell due is not started on
// the old one.
func TestANewZoneDropsAPendingStart(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "routines.json"))
	if err != nil {
		t.Fatal(err)
	}
	bogota, err := time.LoadLocation("America/Bogota")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 4, 10, 0, 0, 0, bogota)
	s.now = func() time.Time { return now }
	r, err := s.Save(Routine{Name: "n", Prompt: "p", Repeat: RepeatDaily, Time: "11:00", Zone: "America/Bogota", Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	now = now.Add(time.Hour)
	due := s.moveOn()
	r.Zone = "Asia/Tokyo"
	if _, err := s.Save(r); err != nil {
		t.Fatal(err)
	}
	f := &fake{}
	s.startDue(due, f)
	if f.ran != 0 {
		t.Fatalf("started %d runs on the old zone", f.ran)
	}
}

// A start taken off the schedule is on disk with the next run, so a harness
// that stops before starting it starts it when it comes back. One that is late
// by then and does not catch up is recorded as missed.
func TestAStartLeftDueSurvivesARestart(t *testing.T) {
	for _, catchUp := range []bool{true, false} {
		path := filepath.Join(t.TempDir(), "routines.json")
		s, err := Open(path)
		if err != nil {
			t.Fatal(err)
		}
		now := friday
		s.now = func() time.Time { return now }
		r, err := s.Save(Routine{Name: "n", Prompt: "p", Repeat: RepeatDaily, Time: "11:00", Enabled: true, CatchUp: catchUp})
		if err != nil {
			t.Fatal(err)
		}
		now = r.Next.Add(time.Minute)
		if due := s.moveOn(); len(due) != 1 {
			t.Fatalf("due = %v", due)
		}

		// The harness stops here. The next one comes back an hour later.
		again, err := Open(path)
		if err != nil {
			t.Fatal(err)
		}
		later := now.Add(time.Hour)
		again.now = func() time.Time { return later }
		f := &fake{}
		again.runDue(f)
		got := again.List()[0]
		if catchUp {
			if f.ran != 1 || len(got.Runs) != 1 || got.Runs[0].Error != "" {
				t.Errorf("catch up: ran %d, runs %+v", f.ran, got.Runs)
			}
		} else if f.ran != 0 || len(got.Runs) != 1 || got.Runs[0].Error == "" {
			t.Errorf("no catch up: ran %d, runs %+v", f.ran, got.Runs)
		}
		if !got.Due.IsZero() {
			t.Errorf("the start is still due: %v", got.Due)
		}
		again.runDue(f)
		if catchUp && f.ran != 1 {
			t.Errorf("the start ran %d times", f.ran)
		}
	}
}

// A start that began before the harness stopped, and was not yet recorded, is
// recorded when the harness comes back rather than started a second time.
func TestAStartThatBeganIsNotRepeated(t *testing.T) {
	path := filepath.Join(t.TempDir(), "routines.json")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	now := friday
	s.now = func() time.Time { return now }
	r, err := s.Save(Routine{Name: "n", Prompt: "p", Repeat: RepeatOnce, Date: "2026-12-04", Time: "11:00", Enabled: true, CatchUp: true})
	if err != nil {
		t.Fatal(err)
	}
	now = r.Next.Add(time.Minute)
	if due := s.moveOn(); len(due) != 1 {
		t.Fatalf("due = %v", due)
	}
	// The conversation starts, and the harness stops before recording it.
	f := &fake{}
	waiting := s.List()[0]
	if _, err := f.RunPromptAs(waiting.DueSession, waiting.Project, waiting.Name, waiting.Prompt, waiting.Mode); err != nil {
		t.Fatal(err)
	}

	again, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	again.now = func() time.Time { return now }
	again.runDue(f)
	got := again.List()[0]
	if f.ran != 1 || len(got.Runs) != 1 || got.Runs[0].Session != waiting.DueSession {
		t.Errorf("ran %d, runs %+v, want the one conversation recorded", f.ran, got.Runs)
	}
}

// A run started by hand leaves the start the schedule took waiting.
func TestRunNowLeavesTheDueStart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "routines.json")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	now := friday
	s.now = func() time.Time { return now }
	r, err := s.Save(Routine{Name: "n", Prompt: "p", Repeat: RepeatDaily, Time: "11:00", Enabled: true, CatchUp: true})
	if err != nil {
		t.Fatal(err)
	}
	now = r.Next.Add(time.Minute)
	due := s.moveOn()
	f := &fake{}
	if _, err := s.RunNow(r.ID, f); err != nil {
		t.Fatal(err)
	}
	if s.List()[0].Due.IsZero() {
		t.Fatal("run now ended the start the schedule took")
	}
	s.startDue(due, f)
	if got := s.List()[0]; f.ran != 2 || !got.Due.IsZero() {
		t.Errorf("ran %d, due %v", f.ran, got.Due)
	}
}

// A missed start whose record cannot be written is tried again on the next
// pass.
func TestAMissedStartIsRecordedOnceTheFileCanBeWritten(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("permissions do not bind root")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "routines.json")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	now := friday
	s.now = func() time.Time { return now }
	r, err := s.Save(Routine{Name: "n", Prompt: "p", Repeat: RepeatDaily, Time: "11:00", Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	now = r.Next.Add(time.Minute)
	s.moveOn()

	again, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	later := now.Add(time.Hour)
	again.now = func() time.Time { return later }
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	f := &fake{}
	again.runDue(f)
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if got := again.List()[0]; len(got.Runs) != 0 {
		t.Fatalf("runs = %+v before the file could be written", got.Runs)
	}
	again.runDue(f)
	if got := again.List()[0]; f.ran != 0 || len(got.Runs) != 1 || got.Runs[0].Error == "" || !got.Due.IsZero() {
		t.Errorf("ran %d, runs %+v, due %v", f.ran, got.Runs, got.Due)
	}
}

// reserved leaves a routine with a start taken off the schedule and not yet
// recorded, as a harness that stopped in between would, and opens it again at
// later.
func reserved(t *testing.T, catchUp bool, later time.Duration) (*Store, Routine) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "routines.json")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	now := friday
	s.now = func() time.Time { return now }
	r, err := s.Save(Routine{Name: "n", Prompt: "p", Repeat: RepeatDaily, Time: "11:00", Enabled: true, CatchUp: catchUp})
	if err != nil {
		t.Fatal(err)
	}
	now = r.Next.Add(time.Minute)
	s.moveOn()
	again, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	at := now.Add(later)
	again.now = func() time.Time { return at }
	return again, again.List()[0]
}

// A start whose conversation has its prompt is recorded with it when the
// harness comes back, however late, and nothing starts again.
func TestAStartThatRanIsRecordedLate(t *testing.T) {
	s, r := reserved(t, false, time.Hour)
	f := &fake{started: map[string]bool{r.DueSession: true}}
	s.runDue(f)
	got := s.List()[0]
	if f.ran != 0 || len(got.Runs) != 1 || got.Runs[0].Session != r.DueSession || got.Runs[0].Error != "" {
		t.Errorf("ran %d, runs %+v", f.ran, got.Runs)
	}
}

// When the next run is due too, the start waiting to be recorded ends first
// and keeps its conversation, and the next one starts on its own.
func TestAWaitingStartEndsBeforeTheNext(t *testing.T) {
	s, r := reserved(t, true, 24*time.Hour)
	f := &fake{started: map[string]bool{r.DueSession: true}}
	s.runDue(f)
	got := s.List()[0]
	if f.ran != 1 || len(got.Runs) != 2 || got.Runs[1].Session != r.DueSession || got.Runs[0].Session == r.DueSession {
		t.Errorf("ran %d, runs %+v", f.ran, got.Runs)
	}
}

// A start reserved before starts carried an id gets one on disk before it
// runs, so a second recovery reuses it.
func TestAnEarlierReservationGetsAnIDFirst(t *testing.T) {
	s, r := reserved(t, true, time.Minute)
	next := slices.Clone(s.list)
	next[0].DueSession = ""
	if err := s.write(next); err != nil {
		t.Fatal(err)
	}
	s.recovered = []string{r.ID}
	f := &fake{}
	due := s.recover(f)
	id := s.List()[0].DueSession
	if len(due) != 1 || id == "" {
		t.Fatalf("due %v, id %q", due, id)
	}
	again, err := Open(s.path)
	if err != nil {
		t.Fatal(err)
	}
	if again.List()[0].DueSession != id {
		t.Errorf("the id on disk is %q, want %q", again.List()[0].DueSession, id)
	}
}

// A start whose record cannot be written is recorded on a later pass without
// starting again.
func TestAStartedRunIsRecordedOnceTheFileCanBeWritten(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("permissions do not bind root")
	}
	s, _ := reserved(t, true, time.Minute)
	dir := filepath.Dir(s.path)
	f := &fake{}
	due := s.recover(f)
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	s.startDue(due, f)
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if f.ran != 1 || len(s.List()[0].Runs) != 0 {
		t.Fatalf("ran %d, runs %+v before the file could be written", f.ran, s.List()[0].Runs)
	}
	s.runDue(f)
	if got := s.List()[0]; f.ran != 1 || len(got.Runs) != 1 || got.Runs[0].Session == "" || !got.Due.IsZero() {
		t.Errorf("ran %d, runs %+v, due %v", f.ran, got.Runs, got.Due)
	}
}

// A start whose conversation cannot be read stays reserved rather than
// recorded as missed.
func TestAnUnreadableStartStaysReserved(t *testing.T) {
	s, r := reserved(t, false, time.Hour)
	f := &fake{unreadable: os.ErrPermission}
	s.runDue(f)
	if got := s.List()[0]; len(got.Runs) != 0 || got.Due.IsZero() || got.DueSession != r.DueSession {
		t.Errorf("runs %+v, due %v", got.Runs, got.Due)
	}
	f.unreadable = nil
	f.started = map[string]bool{r.DueSession: true}
	s.runDue(f)
	if got := s.List()[0]; f.ran != 0 || len(got.Runs) != 1 || got.Runs[0].Session != r.DueSession {
		t.Errorf("ran %d, runs %+v", f.ran, got.Runs)
	}
}

// A skip whose record cannot be written is written on a later pass, and the
// routine is not started in its place.
func TestASkipIsRecordedNotStarted(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("permissions do not bind root")
	}
	s, _ := reserved(t, true, time.Minute)
	s.last[s.List()[0].ID] = "busy"
	f := &fake{busy: true}
	due := s.recover(f)
	dir := filepath.Dir(s.path)
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	s.startDue(due, f)
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	f.busy = false
	s.runDue(f)
	if got := s.List()[0]; f.ran != 0 || len(got.Runs) != 1 || got.Runs[0].Error == "" || !got.Due.IsZero() {
		t.Errorf("ran %d, runs %+v, due %v", f.ran, got.Runs, got.Due)
	}
}

// Recording an earlier start keeps the later one as the start a busy check
// looks at.
func TestRecordingAnEarlierStartKeepsTheLaterOne(t *testing.T) {
	s, r := reserved(t, true, time.Minute)
	s.last[r.ID] = "manual"
	f := &fake{started: map[string]bool{r.DueSession: true}}
	s.runDue(f)
	if s.last[r.ID] != "manual" {
		t.Errorf("last = %q, want the later start", s.last[r.ID])
	}
}

// A start that did nothing stays reserved, and runs on a later pass.
func TestAStartThatDidNothingStaysReserved(t *testing.T) {
	s, r := reserved(t, true, time.Minute)
	f := &fake{unsaved: true}
	s.runDue(f)
	if got := s.List()[0]; len(got.Runs) != 0 || got.DueSession != r.DueSession {
		t.Fatalf("runs %+v, due session %q", got.Runs, got.DueSession)
	}
	f.unsaved = false
	s.runDue(f)
	if got := s.List()[0]; f.ran != 1 || len(got.Runs) != 1 || got.Runs[0].Session != r.DueSession {
		t.Errorf("ran %d, runs %+v", f.ran, got.Runs)
	}
}

// Pausing a routine writes a run whose record could not be written before.
func TestAPauseKeepsAnUnwrittenRun(t *testing.T) {
	s, r := reserved(t, true, time.Minute)
	s.unrecorded[r.ID] = Run{At: s.now(), Session: r.DueSession}
	r.Enabled = false
	if _, err := s.Save(r); err != nil {
		t.Fatal(err)
	}
	if got := s.List()[0]; len(got.Runs) != 1 || got.Runs[0].Session != r.DueSession || !got.Due.IsZero() {
		t.Errorf("runs %+v, due %v", got.Runs, got.Due)
	}
}

// Moving a routine to another project drops a start reserved in the old one.
func TestANewProjectDropsAReservedStart(t *testing.T) {
	s, r := reserved(t, true, time.Minute)
	r.Project = "/elsewhere"
	if _, err := s.Save(r); err != nil {
		t.Fatal(err)
	}
	if got := s.List()[0]; !got.Due.IsZero() || got.DueSession != "" {
		t.Errorf("due %v, session %q", got.Due, got.DueSession)
	}
}
