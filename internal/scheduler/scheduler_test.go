package scheduler

import (
	"database/sql"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/ravenmk2/frt-simulator/internal/store"
)

type recorder struct {
	db     *store.Store
	mu     sync.Mutex
	events []store.Recognition
}

func (r *recorder) Online(string) bool { return false }
func (r *recorder) Recognize(_ string, req store.Recognition) (store.Record, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.events = append(r.events, req)
	return r.db.CommitRecord(store.Record{DeviceID: "d", Kind: "rec", CustomID: req.CustomID, State: "pending"}, req.Progress)
}
func (r *recorder) snapshot() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	var ids []string
	for _, req := range r.events {
		ids = append(ids, req.CustomID)
	}
	return ids
}
func setup(t *testing.T) (*Scheduler, *recorder) {
	t.Helper()
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err = db.Write(func(tx *sql.Tx) error {
		return store.PutDevice(tx, store.Device{ID: "d", Config: store.Defaults()}, false)
	}); err != nil {
		t.Fatal(err)
	}
	rec := &recorder{db: db}
	s, err := New(db, rec)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close(); _ = db.Close() })
	return s, rec
}
func wait(t *testing.T, ok func() bool) {
	t.Helper()
	end := time.Now().Add(4 * time.Second)
	for time.Now().Before(end) {
		if ok() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("schedule deadline exceeded")
}
func TestOneRoundAndOfflinePause(t *testing.T) {
	s, r := setup(t)
	job := Task{Mode: "shuffle", Once: true, CustomIDs: []string{"A", "B", "C"}, MinMs: 1, MaxMs: 3, Success: 100}
	if e := s.Create([]string{"d"}, job); e != nil {
		t.Fatal(e)
	}
	job.Offline = true
	if e := s.Create([]string{"d"}, job); e != nil {
		t.Fatal(e)
	}
	wait(t, func() bool {
		jobs, _ := s.List()
		return len(jobs) == 2 && jobs[0].State == "done" && jobs[1].Count == 0
	})
	ids := r.snapshot()
	slices.Sort(ids)
	if !slices.Equal(ids, job.CustomIDs) {
		t.Fatal(ids)
	}
}
func TestPauseRestartAndResume(t *testing.T) {
	s, r := setup(t)
	job := Task{Mode: "sequence", Once: true, Offline: true, CustomIDs: []string{"A", "B", "C", "D"}, MinMs: 120, MaxMs: 120, Success: 100}
	if e := s.Create([]string{"d"}, job); e != nil {
		t.Fatal(e)
	}
	wait(t, func() bool { return len(r.snapshot()) >= 1 })
	if e := s.Action([]int64{1}, "pause"); e != nil {
		t.Fatal(e)
	}
	before := r.snapshot()
	s.Close()
	again, e := New(s.db, r)
	if e != nil {
		t.Fatal(e)
	}
	defer again.Close()
	jobs, e := again.List()
	if e != nil || jobs[0].State != "paused" || jobs[0].Count != len(before) {
		t.Fatal(jobs, e)
	}
	if e = again.Action([]int64{1}, "start"); e != nil {
		t.Fatal(e)
	}
	wait(t, func() bool { return len(r.snapshot()) == 4 })
	if !slices.Equal(r.snapshot(), job.CustomIDs) {
		t.Fatal(r.snapshot())
	}
}
func TestBoundaries(t *testing.T) {
	task := Task{DailyStart: "23:00", DailyEnd: "06:00"}
	for clock, want := range map[string]bool{"23:00": true, "00:10": true, "05:59": true, "06:00": false, "12:00": false} {
		at, _ := time.Parse("15:04", clock)
		if task.active(at) != want {
			t.Error(clock)
		}
	}
	s, r := setup(t)
	start := time.Now().Add(100 * time.Millisecond)
	end := start.Add(500 * time.Millisecond)
	task = Task{Start: &start, End: &end, Mode: "random", Offline: true, CustomIDs: []string{"one"}, MinMs: 10000, MaxMs: 10000}
	if e := s.Create([]string{"d"}, task); e != nil {
		t.Fatal(e)
	}
	wait(t, func() bool { jobs, _ := s.List(); return jobs[0].State == "done" })
	if len(r.snapshot()) != 1 {
		t.Fatal(r.snapshot())
	}
}

func TestBatchRollbackAndProgressCommit(t *testing.T) {
	s, _ := setup(t)
	task := Task{Mode: "sequence", MinMs: 100, MaxMs: 100}
	if err := s.Create([]string{"d"}, task); err != nil {
		t.Fatal(err)
	}
	if err := s.Action([]int64{1, 999}, "pause"); err == nil {
		t.Fatal("missing task accepted")
	}
	jobs, e := s.List()
	if e != nil || len(jobs) != 1 || jobs[0].State != "running" || s.jobs[1] == nil {
		t.Fatal("batch was partially applied", jobs, e)
	}
	_, e = s.db.CommitRecord(store.Record{DeviceID: "d", Kind: "rec", State: "pending"}, &store.TaskProgress{ID: 999, Data: "{}"})
	if e == nil {
		t.Fatal("task checkpoint should fail")
	}
	if _, n, e := s.db.Records("", "", 0, 5); n != 0 || e != nil {
		t.Fatal("orphaned event", n, e)
	}
	if e = s.Action([]int64{1}, "stop"); e != nil {
		t.Fatal(e)
	}
	if e = s.Action([]int64{1}, "pause"); e != nil {
		t.Fatal(e)
	}
	jobs, e = s.List()
	if e != nil || jobs[0].State != "stopped" {
		t.Fatal("pause revived a stopped task", jobs, e)
	}
}
