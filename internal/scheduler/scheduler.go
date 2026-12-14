// Package scheduler runs independent, durable per-device recognition jobs.
package scheduler

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"math/rand/v2"
	"slices"
	"sync"
	"time"

	"github.com/ravenmk2/frt-simulator/internal/store"
)

type Task struct {
	ID         int64      `json:"id"`
	Name       string     `json:"name"`
	DeviceID   string     `json:"deviceId"`
	Mode       string     `json:"mode"`
	CustomIDs  []string   `json:"customIds"`
	Start      *time.Time `json:"start"`
	End        *time.Time `json:"end"`
	DailyStart string     `json:"dailyStart"`
	DailyEnd   string     `json:"dailyEnd"`
	MinMs      int        `json:"minMs"`
	MaxMs      int        `json:"maxMs"`
	Limit      int        `json:"limit"`
	Once       bool       `json:"once"`
	Success    int        `json:"success"`
	Picture    int        `json:"picture"`
	Offline    bool       `json:"offline"`
	StaggerMs  int        `json:"staggerMs"`
	Direction  string     `json:"direction"`
	State      string     `json:"state"`
	Count      int        `json:"count"`
	Failed     int        `json:"failed"`
	Error      string     `json:"error"`
}

func (t Task) validate() error {
	seen := make(map[string]bool, len(t.CustomIDs))
	for _, id := range t.CustomIDs {
		if id == "" || seen[id] {
			return errors.New("任务人员编号为空或重复")
		}
		seen[id] = true
	}
	if t.MinMs < 1 || t.MaxMs < t.MinMs || t.MaxMs > 86400000 || t.Limit < 0 || t.Success < 0 || t.Success > 100 || t.Picture < 0 || t.Picture > 100 || t.StaggerMs < 0 || t.StaggerMs > 86400000 {
		return errors.New("请检查识别间隔、次数或比例")
	}
	if t.Mode != "sequence" && t.Mode != "shuffle" && t.Mode != "random" {
		return errors.New("选人方式无效")
	}
	if t.Direction != "" && t.Direction != "entr" && t.Direction != "exit" && t.Direction != "unknow" {
		return errors.New("方向无效")
	}
	if t.Start != nil && t.End != nil && !t.End.After(*t.Start) {
		return errors.New("结束时间须晚于开始时间")
	}
	if t.DailyStart != "" || t.DailyEnd != "" {
		for _, clock := range []string{t.DailyStart, t.DailyEnd} {
			if _, e := time.Parse("15:04", clock); e != nil {
				return errors.New("每日时段请使用 HH:mm")
			}
		}
	}
	return nil
}
func (t Task) active(now time.Time) bool {
	if t.Start != nil && now.Before(*t.Start) {
		return false
	}
	a, b := t.DailyStart, t.DailyEnd
	clock := now.Format("15:04")
	if a == b {
		return true
	}
	if a < b {
		return clock >= a && clock < b
	}
	return clock >= a || clock < b
}

type Terminal interface {
	Online(string) bool
	Recognize(string, store.Recognition) (store.Record, error)
}
type Scheduler struct {
	db       *store.Store
	terminal Terminal
	mu       sync.Mutex
	jobs     map[int64]*worker
	attempts chan struct{}
	closed   bool
}
type worker struct {
	cancel context.CancelFunc
	done   chan struct{}
	device string
}

func New(db *store.Store, m Terminal) (*Scheduler, error) {
	s := &Scheduler{db: db, terminal: m, jobs: map[int64]*worker{}, attempts: make(chan struct{}, 16)}
	list, err := s.List()
	if err != nil {
		return nil, err
	}
	for _, task := range list {
		if task.State == "running" {
			s.launch(task)
		}
	}
	return s, nil
}
func (s *Scheduler) List() ([]Task, error) {
	out := []Task{}
	for _, r := range s.db.Tasks() {
		t, err := decodeTask(r)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, nil
}
func (s *Scheduler) Create(ids []string, t Task) error {
	if err := t.validate(); err != nil {
		return err
	}
	if len(ids) == 0 || t.ID != 0 && len(ids) != 1 {
		return store.ErrInvalid
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return context.Canceled
	}
	if t.ID != 0 {
		s.cancel(t.ID)
	}
	t.Count = 0
	t.Failed = 0
	t.Error = ""
	t.State = "running"
	rows := make([]store.TaskRow, len(ids))
	for i, id := range ids {
		t.DeviceID = id
		rows[i] = store.TaskRow{ID: t.ID, Device: id, Data: store.JSON(t)}
	}
	e := s.db.ChangeTasks(rows)
	if e != nil {
		// A failed edit must not orphan a previously running schedule.
		if t.ID != 0 {
			if old, err := s.load(t.ID); err == nil && old.State == "running" {
				s.launch(old)
			}
		}
		return e
	}
	for _, r := range rows {
		t.ID, t.DeviceID = r.ID, r.Device
		s.launch(t)
	}
	return nil
}
func (s *Scheduler) load(id int64) (Task, error) {
	for _, r := range s.db.Tasks() {
		if r.ID == id {
			return decodeTask(r)
		}
	}
	return Task{}, sql.ErrNoRows
}
func decodeTask(r store.TaskRow) (Task, error) {
	var t Task
	err := json.Unmarshal([]byte(r.Data), &t)
	t.ID, t.DeviceID = r.ID, r.Device
	return t, err
}
func (s *Scheduler) Action(ids []int64, action string) error {
	if len(ids) == 0 || (action != "pause" && action != "stop" && action != "start" && action != "delete") {
		return store.ErrInvalid
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return context.Canceled
	}

	// Stop all affected workers before acquiring the write connection. A worker
	// may itself be committing its final event, so waiting inside Write deadlocks.
	selected := map[int64]bool{}
	for _, id := range ids {
		selected[id] = true
		if w := s.jobs[id]; w != nil {
			w.cancel()
		}
	}
	for id := range selected {
		s.cancel(id)
	}
	var launch []Task
	err := func() error {
		all := map[int64]store.TaskRow{}
		for _, row := range s.db.Tasks() {
			all[row.ID] = row
		}
		var changes []store.TaskRow
		for id := range selected {
			row, ok := all[id]
			if !ok {
				return sql.ErrNoRows
			}
			if action == "delete" {
				row.Data = ""
				changes = append(changes, row)
				continue
			}
			t, e := decodeTask(row)
			if e != nil {
				return e
			}
			switch action {
			case "pause":
				if t.State != "running" {
					continue
				}
				t.State = "paused"
			case "stop":
				if t.State != "running" && t.State != "paused" {
					continue
				}
				t.State = "stopped"
			case "start":
				if t.State == "done" || t.State == "stopped" {
					t.Count = 0
					t.Failed = 0
					t.Error = ""
				}
				t.State = "running"
				launch = append(launch, t)
			}
			row.Data = store.JSON(t)
			changes = append(changes, row)
		}
		return s.db.ChangeTasks(changes)
	}()
	if err != nil {
		for id := range selected {
			if t, e := s.load(id); e == nil && t.State == "running" {
				s.launch(t)
			}
		}
		return err
	}
	for _, t := range launch {
		s.launch(t)
	}
	return nil
}

// A transient write failure must not leave a running task with no worker.
func (s *Scheduler) persistUntilSaved(ctx context.Context, t Task) bool {
	for {
		if err := s.db.SaveTask(t.DeviceID, t.ID, store.JSON(t)); err == nil {
			return true
		}
		select {
		case <-ctx.Done():
			return false
		case <-time.After(time.Second):
		}
	}
}
func (s *Scheduler) cancel(id int64) {
	if w := s.jobs[id]; w != nil {
		w.cancel()
		<-w.done
		delete(s.jobs, id)
	}
}
func (s *Scheduler) RemoveDevice(device string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, w := range s.jobs {
		if w.device == device {
			s.cancel(id)
		}
	}
}
func (s *Scheduler) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed = true
	for _, w := range s.jobs {
		w.cancel()
	}
	for id := range s.jobs {
		s.cancel(id)
	}
}
func (s *Scheduler) launch(t Task) {
	ctx, cancel := context.WithCancel(context.Background())
	w := &worker{cancel: cancel, done: make(chan struct{}), device: t.DeviceID}
	s.jobs[t.ID] = w
	go func() { defer close(w.done); s.run(ctx, t) }()
}
func (s *Scheduler) run(ctx context.Context, t Task) {
	wait := time.Duration(rand.IntN(t.StaggerMs+1)) * time.Millisecond
	if t.Start != nil {
		wait += max(time.Until(*t.Start), 0)
	}
	var people []string
	var refresh time.Time
	var cursor int
	for {
		if t.End != nil {
			wait = min(wait, time.Until(*t.End))
		}
		if wait > 0 {
			select {
			case <-ctx.Done():
				return
			case <-time.After(wait):
			}
		}
		if ctx.Err() != nil {
			return
		}
		now := time.Now()
		if t.End != nil && !now.Before(*t.End) || t.Limit > 0 && t.Count >= t.Limit {
			t.State = "done"
			s.persistUntilSaved(ctx, t)
			return
		}
		wait = time.Second
		if !t.active(now) || !t.Offline && !s.terminal.Online(t.DeviceID) {
			continue
		}
		// Keep each attempt's roster read, lookup and commit close together
		// in the device cache. Leave room for MQTT acknowledgements and the UI.
		select {
		case <-ctx.Done():
			return
		case s.attempts <- struct{}{}:
		}
		done := func() bool {
			defer func() { <-s.attempts }()
			now = time.Now()
			if ctx.Err() != nil {
				return true
			}
			if t.End != nil && !now.Before(*t.End) {
				wait = 0
				return false
			}
			if !t.active(now) {
				return false
			}
			if len(people) == 0 || t.Mode == "random" && !t.Once && len(t.CustomIDs) == 0 && now.After(refresh) {
				var err error
				if len(t.CustomIDs) > 0 {
					people = slices.Clone(t.CustomIDs)
				} else {
					people, err = s.db.PersonIDs(t.DeviceID)
				}
				if err != nil || len(people) == 0 {
					if t.Error != "人员库为空" {
						t.Error = "人员库为空"
						s.persistUntilSaved(ctx, t)
					}
					return false
				}
				refresh = now.Add(30 * time.Second)
				if t.Once && t.Count >= len(people) {
					t.State = "done"
					s.persistUntilSaved(ctx, t)
					return true
				}
				cursor = t.Count % len(people)
				if t.Mode == "shuffle" || t.Mode == "random" && t.Once {
					rng := rand.New(rand.NewPCG(uint64(t.ID), uint64(t.Count/len(people))))
					rng.Shuffle(len(people), func(i, j int) { people[i], people[j] = people[j], people[i] })
				}
			}
			idx := cursor
			if t.Mode == "random" && !t.Once {
				idx = rand.IntN(len(people))
			}
			pic := rand.IntN(100) < t.Picture
			status := 1
			if rand.IntN(100) >= t.Success {
				status = 2
			}
			person := people[idx]
			t.Error = ""
			t.Count++
			cursor++
			if cursor >= len(people) && (t.Mode != "random" || t.Once) {
				people = nil
				if t.Once {
					t.State = "done"
				}
			}
			if t.Limit > 0 && t.Count >= t.Limit {
				t.State = "done"
			}
			_, err := s.terminal.Recognize(t.DeviceID, store.Recognition{
				CustomID: person, Picture: &pic, Status: status, Direction: t.Direction, Offline: t.Offline,
				Progress: &store.TaskProgress{ID: t.ID, Data: store.JSON(t)},
			})
			if err != nil {
				t.Error = err.Error()
				t.Failed++
				if !s.persistUntilSaved(ctx, t) {
					return true
				}
			}
			if t.State == "done" {
				return true
			}
			wait = time.Duration(t.MinMs+rand.IntN(t.MaxMs-t.MinMs+1)) * time.Millisecond
			return false
		}()
		if done {
			return
		}

	}
}

// ResumeDevices restores running jobs if moving the device directories failed.
func (s *Scheduler) ResumeDevices(devices map[string]store.Device) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return context.Canceled
	}
	jobs, err := s.List()
	if err != nil {
		return err
	}
	for _, t := range jobs {
		if _, ok := devices[t.DeviceID]; ok && t.State == "running" && s.jobs[t.ID] == nil {
			s.launch(t)
		}
	}
	return nil
}
