package routines

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/jesdga95/quecto-harness/internal/config"
)

func instant(s string) time.Time {
	v, err := time.Parse(time.RFC3339, s)
	if err != nil {
		panic(err)
	}
	return v
}

func TestCronDates(t *testing.T) {
	ny, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		expr, after, want string
		zone              *time.Location
	}{
		{"30 2 * * *", "2026-03-08T00:00:00-05:00", "2026-03-09T02:30:00-04:00", ny},
		{"30 1 * * *", "2026-11-01T00:00:00-04:00", "2026-11-01T01:30:00-04:00", ny},
		{"30 1 * * *", "2026-11-01T01:30:00-04:00", "2026-11-02T01:30:00-05:00", ny},
		{"30 1 * * *", "2026-11-01T01:00:00-05:00", "2026-11-02T01:30:00-05:00", ny},
		{"5-20/5 1,4 29 2 *", "2096-02-29T04:20:00Z", "2104-02-29T01:05:00Z", time.UTC},
		{"0 0 31 2 7", "2026-02-01T00:00:00Z", "2026-02-08T00:00:00Z", time.UTC},
		{"0 0 */2 * 1", "2026-11-28T12:00:00Z", "2026-11-29T00:00:00Z", time.UTC},
		{"0 0 1,* * 1", "2026-11-28T12:00:00Z", "2026-11-30T00:00:00Z", time.UTC},
		{"0 0 *,1 * 1", "2026-11-28T12:00:00Z", "2026-11-30T00:00:00Z", time.UTC},
		{"0 0 1 * 1-7", "2026-11-28T12:00:00Z", "2026-12-01T00:00:00Z", time.UTC},
		{"@hourly", "2026-03-02T14:59:00Z", "2026-03-02T15:00:00Z", time.UTC},
		{"@daily", "2026-03-02T00:00:00Z", "2026-03-03T00:00:00Z", time.UTC},
	} {
		spec, err := parseSchedule(tt.expr)
		if err != nil {
			t.Fatal(err)
		}
		got := spec.next(instant(tt.after), time.Time{}, tt.zone)
		if !got.Equal(instant(tt.want)) {
			t.Errorf("%s after %s: got %s want %s", tt.expr, tt.after, got, tt.want)
		}
	}
	spec, _ := parseSchedule("* 1 * * *")
	if got := spec.latest(instant("2026-11-01T01:03:00-05:00"), time.Time{}, ny); !got.Equal(instant("2026-11-01T01:59:00-04:00")) {
		t.Errorf("Repeated hour recovered at %v", got)
	}
	spec, _ = parseSchedule("0 0 31 2 *")
	if got := spec.next(time.Now(), time.Time{}, time.UTC); !got.IsZero() {
		t.Fatal(got)
	}
	for _, expr := range []string{"", "@weekly", "@every 0m", "@every 90s", "0 0 * JAN *", "60 0 * * *", "/0 0 * * *", "5-1 0 * * *", "* * * * 8", "* * * * 0-7/0"} {
		if _, err := parseSchedule(expr); err == nil {
			t.Errorf("Accepted %q", expr)
		}
	}
}

type fakeEngine struct {
	started []string
	states  map[string]string
	fail    error
}

func (e *fakeEngine) StartRoutine(id, routine, run, name, project, choice, prompt, trigger string, due time.Time, mode config.Mode) error {
	if e.fail != nil {
		return e.fail
	}
	e.started = append(e.started, id)
	e.states[id] = "running"
	return nil
}
func (e *fakeEngine) RoutineOutcome(string) (time.Time, string) { return time.Time{}, "" }

func (e *fakeEngine) RoutineStatus(id string) (string, string, bool) {
	s, ok := e.states[id]
	return s, "", ok
}

type rig struct {
	*Manager
	clock time.Time
	eng   *fakeEngine
	zone  *time.Location
}

func newRig(t *testing.T) *rig {
	t.Helper()
	e := &fakeEngine{states: map[string]string{}}
	r := &rig{clock: instant("2026-01-01T10:12:03Z"), eng: e, zone: time.UTC}
	r.Manager = Open(context.Background(), t.TempDir(), e, func(Definition) error { return nil })
	r.now = func() time.Time { return r.clock }
	r.location = func() (*time.Location, string) { return r.zone, r.zone.String() }
	r.state.Zone = "UTC"
	return r
}
func ptr[T any](v T) *T { return &v }
func (r *rig) add(t *testing.T, name, spec, project string) Definition {
	t.Helper()
	d, err := r.Edit("", Edit{Name: &name, Schedule: &spec, Project: &project, Prompt: ptr("Check files")})
	if err != nil {
		t.Fatal(err)
	}
	return d
}
func (r *rig) step(t *testing.T) {
	t.Helper()
	if _, err := r.tick(); err != nil {
		t.Fatal(err)
	}
}

func TestRecoveryWindowAndAnchor(t *testing.T) {
	for _, tt := range []struct {
		delay                           time.Duration
		policy, wantTrigger, wantStatus string
	}{
		{168 * time.Hour, "run_once", "recovered", "running"},
		{168*time.Hour + time.Nanosecond, "run_once", "scheduled", "skipped"},
		{time.Hour, "skip", "scheduled", "skipped"},
		{0, "skip", "scheduled", "running"},
	} {
		r := newRig(t)
		d := r.add(t, "Monthly", "0 9 2 * *", "/project")
		if d.Missed != "run_once" {
			t.Fatal(d)
		}
		if _, err := r.Edit(d.ID, Edit{Missed: &tt.policy}); err != nil {
			t.Fatal(err)
		}
		r.clock = d.Next.Add(tt.delay)
		r.step(t)
		s := r.Snapshot()
		if len(s.Runs) != 1 || s.Runs[0].Status != tt.wantStatus || s.Runs[0].Trigger != tt.wantTrigger {
			t.Fatalf("%v: %+v", tt, s)
		}
		r.clock = r.clock.Add(-time.Hour)
		r.step(t)
		if len(r.Snapshot().Runs) != 1 {
			t.Fatal("Ran again after clock rollback")
		}
	}
	r := newRig(t)
	d := r.add(t, "Two hourly", "@every 2h", "/project")
	r.clock = d.Anchor.Add(10*time.Hour + 19*time.Minute)
	r.step(t)
	s := r.Snapshot()
	if s.Runs[0].Trigger != "recovered" || !s.Runs[0].ScheduledAt.Equal(d.Anchor.Add(10*time.Hour)) || !s.Routines[0].Next.Equal(d.Anchor.Add(12*time.Hour)) {
		t.Fatal(s)
	}
}

func TestCalendarReservationsAndReadState(t *testing.T) {
	r := newRig(t)
	a := r.add(t, "Outer", "@hourly", "/project")
	b := r.add(t, "Inner", "@hourly", "/project/child")
	r.clock = *a.Next
	r.step(t)
	s := r.Snapshot()
	if len(r.eng.started) != 1 || len(s.Runs) != 2 || s.Runs[0].Status != "skipped" {
		t.Fatal(s)
	}
	first, second := a, b
	if b.ID < a.ID {
		first, second = b, a
	}
	if s.Runs[1].RoutineID != first.ID || s.Runs[0].RoutineID != second.ID {
		t.Fatal(s.Runs)
	}
	run := s.Runs[1]
	r.eng.states[run.SessionID] = "waiting_answer"
	r.step(t)
	rev := r.Snapshot().Runs[1].Revision
	if err := r.Read(run.ID, rev); err != nil {
		t.Fatal(err)
	}
	r.eng.states[run.SessionID] = "completed"
	r.step(t)
	if err := r.Read(run.ID, rev); err != nil {
		t.Fatal(err)
	}
	s = r.Snapshot()
	if s.Unread != 2 || s.Runs[1].Revision <= s.Runs[1].Seen {
		t.Fatal(s)
	}
	if err := r.Delete(run.RoutineID); err != nil {
		t.Fatal(err)
	}
	s = r.Snapshot()
	if len(s.Runs) != 1 || s.Runs[0].RoutineID != second.ID || s.Runs[0].BlockingRun != "" || s.Unread != 1 {
		t.Fatal(s)
	}
	if r.eng.states[run.SessionID] != "completed" {
		t.Fatal("Lost the conversation")
	}
	if err := r.Delete(second.ID); err != nil {
		t.Fatal(err)
	}
	if s := r.Snapshot(); len(s.Runs) != 0 || s.Unread != 0 {
		t.Fatal(s)
	}
}

func TestDeleteWaitsForTheFinalRevisionToBeRead(t *testing.T) {
	for _, status := range []string{"running", "waiting_permission", "waiting_answer"} {
		t.Run(status, func(t *testing.T) {
			r := newRig(t)
			d := r.add(t, "Check", "@daily", "/project")
			run, err := r.Manual(d.ID, "manual")
			if err != nil {
				t.Fatal(err)
			}
			r.eng.states[run.SessionID] = status
			if err := r.Delete(d.ID); err != nil {
				t.Fatal(err)
			}
			s := r.Snapshot()
			if len(s.Routines) != 0 || len(s.Runs) != 1 || s.Runs[0].Status != status {
				t.Fatal(s)
			}
			rev := s.Runs[0].Revision
			if err := r.Read(run.ID, rev); err != nil {
				t.Fatal(err)
			}
			r.eng.states[run.SessionID] = "completed"
			r.step(t)
			fresh := Open(context.Background(), filepath.Dir(r.path), r.eng, r.check)
			if err := fresh.Read(run.ID, rev); err != nil {
				t.Fatal(err)
			}
			s = fresh.Snapshot()
			if len(s.Runs) != 1 || s.Unread != 1 || s.Runs[0].Status != "completed" || !s.Runs[0].DismissOnRead {
				t.Fatal(s)
			}
			if err := fresh.Read(run.ID, s.Runs[0].Revision); err != nil {
				t.Fatal(err)
			}
			reopened := Open(context.Background(), filepath.Dir(r.path), r.eng, r.check).Snapshot()
			if reopened.Error != "" || len(reopened.Runs) != 0 || reopened.Unread != 0 || r.eng.states[run.SessionID] != "completed" {
				t.Fatal(reopened)
			}
		})
	}
}

func TestDeleteObservesCompletionBeforeTheNextTick(t *testing.T) {
	for _, status := range []string{"completed", "failed", "interrupted", "stopped"} {
		t.Run(status, func(t *testing.T) {
			r := newRig(t)
			d := r.add(t, "Check", "@daily", "/project")
			run, err := r.Manual(d.ID, "manual")
			if err != nil {
				t.Fatal(err)
			}
			r.eng.states[run.SessionID] = status
			if err := r.Delete(d.ID); err != nil {
				t.Fatal(err)
			}
			if s := r.Snapshot(); len(s.Runs) != 0 || s.Unread != 0 {
				t.Fatal(s)
			}
		})
	}
}

func TestReopenCleansDeletedHistoryAndRecoversActiveRun(t *testing.T) {
	r := newRig(t)
	d := r.add(t, "Check", "@daily", "/project")
	first, err := r.Manual(d.ID, "first")
	if err != nil {
		t.Fatal(err)
	}
	r.eng.states[first.SessionID] = "completed"
	r.step(t)
	last, err := r.Manual(d.ID, "last")
	if err != nil {
		t.Fatal(err)
	}
	saved := r.state.clone()
	saved.Routines = []Definition{}
	if err := r.put(saved); err != nil {
		t.Fatal(err)
	}
	fresh := Open(context.Background(), filepath.Dir(r.path), r.eng, r.check)
	s := fresh.Snapshot()
	if s.Error != "" || len(s.Runs) != 1 || s.Unread != 1 || s.Runs[0].ID != last.ID || s.Runs[0].Status != "interrupted" {
		t.Fatal(s)
	}
	raw, err := os.ReadFile(r.path)
	if err != nil {
		t.Fatal(err)
	}
	var disk state
	if err := json.Unmarshal(raw, &disk); err != nil || len(disk.Runs) != 1 || disk.Runs[0].ID != last.ID || !disk.Runs[0].DismissOnRead {
		t.Fatalf("Saved inbox: %s (%v)", raw, err)
	}
}

func TestConcurrentClicksAndReopen(t *testing.T) {
	r := newRig(t)
	d := r.add(t, "Manual", "@daily", "/project")
	_, err := r.Edit(d.ID, Edit{Enabled: ptr(false)})
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := r.Manual(d.ID, "one"); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	s := r.Snapshot()
	if len(r.eng.started) != 1 || len(s.Runs) != 1 || s.Routines[0].Next != nil {
		t.Fatal(s)
	}
	if _, err = r.Manual(d.ID, "another"); !errors.Is(err, ErrBusy) {
		t.Fatal(err)
	}
	fresh := Open(context.Background(), filepath.Dir(r.path), r.eng, r.check)
	snap := fresh.Snapshot()
	if snap.Runs[0].Status != "interrupted" || snap.Unread != 1 {
		t.Fatal(snap)
	}
	same, err := fresh.Manual(d.ID, "one")
	if err != nil || same.ID != s.Runs[0].ID || len(r.eng.started) != 1 {
		t.Fatal(same, err)
	}
}

func TestUnavailableStorageAndBadCalendar(t *testing.T) {
	r := newRig(t)
	d := r.add(t, "Daily", "@daily", "/project")
	original := r.path
	r.path = filepath.Join(original, "impossible")
	if _, err := r.Manual(d.ID, "fail"); err == nil || len(r.eng.started) != 0 {
		t.Fatal("Started without a durable reservation")
	}
	if err := os.WriteFile(original, []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	bad := Open(context.Background(), filepath.Dir(original), r.eng, r.check)
	if bad.Snapshot().Error == "" {
		t.Fatal("Missing parse error")
	}
	if _, err := bad.Edit("", Edit{}); !errors.Is(err, ErrClosed) {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(original)
	if string(raw) != "{" {
		t.Fatal("Overwrote unreadable calendar")
	}
}

func TestZoneChangeAndReenable(t *testing.T) {
	r := newRig(t)
	d := r.add(t, "Daily", "@daily", "/project")
	r.clock = r.clock.Add(3 * 24 * time.Hour)
	r.zone = time.FixedZone("Other", -5*3600)
	r.step(t)
	s := r.Snapshot()
	if len(s.Runs) != 0 || s.Zone != "Other" || s.Routines[0].Next.UTC().Hour() != 5 {
		t.Fatal(s)
	}
	if _, err := r.Edit(d.ID, Edit{Enabled: ptr(false)}); err != nil {
		t.Fatal(err)
	}
	r.clock = r.clock.Add(12 * 24 * time.Hour)
	if _, err := r.Edit(d.ID, Edit{Enabled: ptr(true)}); err != nil {
		t.Fatal(err)
	}
	r.step(t)
	if len(r.Snapshot().Runs) != 0 {
		t.Fatal("Recovered an intentional pause")
	}
}

func TestDeletePreservesTerminalBeforeNextTick(t *testing.T) {
	r := newRig(t)
	d := r.add(t, "Check", "@daily", "/project")
	run, err := r.Manual(d.ID, "manual")
	if err != nil {
		t.Fatal(err)
	}
	if err := r.BeforeSessionDelete(run.SessionID); !errors.Is(err, ErrBusy) {
		t.Fatalf("Active session deletion: %v", err)
	}
	r.eng.states[run.SessionID] = "completed"
	if err := r.BeforeSessionDelete(run.SessionID); err != nil {
		t.Fatal(err)
	}
	delete(r.eng.states, run.SessionID)
	r.step(t)
	if got := r.Snapshot().Runs[0]; got.Status != "completed" || got.FinishedAt == nil {
		t.Fatal(got)
	}
}

func TestProposedIntervalKeepsReviewedTime(t *testing.T) {
	r := newRig(t)
	p, err := r.Propose(Edit{Name: ptr("Check"), Project: ptr("/project"), Prompt: ptr("Inspect"), Schedule: ptr("@every 1h")})
	if err != nil {
		t.Fatal(err)
	}
	r.clock = r.clock.Add(5 * time.Minute)
	d, err := r.Confirm(p)
	if err != nil || !d.Next.Equal(*p.Next) || d.ID != p.ID {
		t.Fatal(d, err)
	}
	if _, err = r.Confirm(p); err == nil {
		t.Fatal("confirmed twice")
	}
	pending, err := r.Propose(Edit{Name: ptr("Second"), Project: ptr("/project"), Prompt: ptr("Inspect"), Schedule: ptr("@every 2h")})
	if err != nil {
		t.Fatal(err)
	}
	r.clock = *pending.Next
	if _, err = r.Confirm(pending); err == nil || len(r.Snapshot().Routines) != 1 {
		t.Fatal("saved an expired proposal", err)
	}
}
