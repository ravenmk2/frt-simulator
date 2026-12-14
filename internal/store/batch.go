package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// The batch journal contains only the affected metadata, never a copy of
// a device database. An interrupted batch is undone before discovery.
type change struct {
	Dir     string
	Device  *Device
	Create  bool
	Tasks   []TaskRow
	States  []priorState
	Library *libraryChange
}
type priorState struct {
	ID    int64
	State string
}
type libraryChange struct {
	Template, Delete bool
	ID, Name, Config string
}

func replayFilter(old, c Config) (string, []any, error) {
	if !c.Resume || c.BeginTime == "" || old.Resume && old.BeginTime == c.BeginTime {
		return "", nil, nil
	}
	t, err := c.ReplayStart()
	if err != nil {
		return "", nil, err
	}
	return " WHERE stamp>=? AND ((kind='rec' AND ?) OR (kind='snap' AND ?)) AND state<>'pending'", []any{t.UnixMilli(), c.Upload != 0, c.Stranger}, nil
}

func (s *Store) before(c change) (change, error) {
	if c.Library != nil {
		l := *c.Library
		l.Delete = false
		return change{Library: &l}, nil
	}
	b := change{Dir: c.Dir, Create: c.Create}
	if c.Create {
		b.Device = c.Device
		return b, nil
	}
	if c.Device != nil {
		e := s.devices[c.Device.ID]
		d := e.device
		b.Device = &d
		where, args, err := replayFilter(d.Config, c.Device.Config)
		if err != nil {
			return b, err
		}
		if where != "" {
			if err = s.pin(e); err != nil {
				return b, err
			}
			defer s.unpin(e)
			rows, err := e.db.Query("SELECT id,state FROM record"+where, args...)
			if err != nil {
				return b, err
			}
			defer func() { _ = rows.Close() }()
			for rows.Next() {
				var r priorState
				if err = rows.Scan(&r.ID, &r.State); err != nil {
					return b, err
				}
				b.States = append(b.States, r)
			}
			return b, rows.Err()
		}
	}
	for _, t := range c.Tasks {
		t.Data = s.devices[t.Device].tasks[t.ID]
		b.Tasks = append(b.Tasks, t)
	}
	return b, nil
}

// Called with the exclusive gate. A single existing device needs only its
// SQLite transaction. Multi-file operations use an idempotent undo log.
func (s *Store) apply(plan []change) error {
	if s.closed {
		return errors.New("store closed")
	}
	if len(plan) == 0 {
		return nil
	}
	if len(plan) == 1 && !plan[0].Create {
		return s.execute(plan[0], false)
	}
	undo := make([]change, len(plan))
	for i, c := range plan {
		b, err := s.before(c)
		if err != nil {
			return err
		}
		undo[i] = b
	}
	path := filepath.Join(s.Root, "tmp", "batch.json")
	if err := saveJournal(path, undo); err != nil {
		return err
	}
	err := s.executeBatch(plan)
	if err == nil {
		err = os.Remove(path)
	}
	if err != nil {
		if rollback := s.rollback(undo, path); rollback != nil {
			s.closed = true
			return errors.Join(err, fmt.Errorf("batch recovery required: %w", rollback))
		}
	}
	return err
}

// Device updates target distinct, existing entries. Limit simultaneous
// opens/checkpoints and wait for every writer before rollback or publication.
func (s *Store) executeBatch(plan []change) error {
	if plan[0].Create || plan[len(plan)-1].Library != nil {
		for _, c := range plan {
			if err := s.execute(c, false); err != nil {
				return err
			}
		}
		return nil
	}
	var wg sync.WaitGroup
	var first error
	var once sync.Once
	workers := min(8, len(plan))
	for i := range workers {
		wg.Go(func() {
			for j := i; j < len(plan); j += workers {
				if err := s.execute(plan[j], false); err != nil {
					once.Do(func() { first = err })
					return
				}
			}
		})
	}
	wg.Wait()
	return first
}

func saveJournal(path string, undo []change) error {
	f, err := os.CreateTemp(filepath.Dir(path), "journal-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(f.Name()) }()
	if err = json.NewEncoder(f).Encode(undo); err == nil {
		err = f.Sync()
	}
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}
func (s *Store) rollback(undo []change, path string) error {
	for i := len(undo) - 1; i >= 0; i-- {
		if err := s.execute(undo[i], true); err != nil {
			return err
		}
	}
	return os.Remove(path)
}

func (s *Store) execute(c change, undo bool) error {
	if c.Library != nil {
		l := c.Library
		table := "device_group"
		if l.Template {
			table = "template"
		}
		if l.Delete {
			_, err := s.Exec("DELETE FROM "+table+" WHERE id=?", l.ID)
			return err
		}
		if l.Template {
			_, err := s.Exec("INSERT OR IGNORE INTO template VALUES(?,?,?)", l.ID, l.Name, l.Config)
			return err
		}
		_, err := s.Exec("INSERT OR IGNORE INTO device_group VALUES(?,?)", l.ID, l.Name)
		return err
	}
	if !validFolder(c.Dir) {
		return ErrInvalid
	}
	dir := filepath.Join(s.Root, "devices", c.Dir)
	var id string
	if c.Device != nil {
		id = c.Device.ID
	} else if len(c.Tasks) > 0 {
		id = c.Tasks[0].Device
	} else {
		return ErrInvalid
	}
	e := s.devices[id]
	if c.Create {
		if undo {
			if e != nil {
				if err := s.detach(e); err != nil {
					return err
				}
				delete(s.devices, id)
			}
			return os.RemoveAll(dir)
		}
		if err := os.Mkdir(dir, 0700); err != nil {
			return err
		}
		d := cloneDevice(*c.Device)
		d.Persons = 0
		e = &entry{path: filepath.Join(dir, "device.db"), device: d, tasks: map[int64]string{}}
		if err := s.connect(e, deviceSchema); err != nil {
			return err
		}
		_, err := e.db.Exec("INSERT INTO device(id,name,group_id,template_id,config,enabled) VALUES(?,?,nullif(?,''),nullif(?,''),?,?)", id, d.Name, d.GroupID, d.TemplateID, JSON(d.Config), d.Enabled)
		s.unpin(e)
		if err != nil {
			return errors.Join(err, s.detach(e))
		}
		s.devices[id] = e
		return nil
	}
	if e == nil && undo {
		// Startup recovery runs before the in-memory catalog is built.
		tmp := &entry{path: filepath.Join(dir, "device.db")}
		if err := s.pin(tmp); err != nil {
			return err
		}
		err := tmp.commit(c, true)
		s.unpin(tmp)
		return errors.Join(err, s.detach(tmp))
	}
	if e == nil || e.folder() != c.Dir {
		return sql.ErrNoRows
	}
	if err := s.pin(e); err != nil {
		return err
	}
	defer s.unpin(e)
	return e.commit(c, undo)
}

func (e *entry) commit(c change, undo bool) error {
	var where string
	var args []any
	var err error
	if c.Device != nil && !undo {
		where, args, err = replayFilter(e.device.Config, c.Device.Config)
		if err != nil {
			return err
		}
	}
	err = write(e.db, func(tx *sql.Tx) error {
		if d := c.Device; d != nil {
			if _, err := tx.Exec("UPDATE device SET name=?,group_id=nullif(?,''),template_id=nullif(?,''),config=?,enabled=? WHERE id=?", d.Name, d.GroupID, d.TemplateID, JSON(d.Config), d.Enabled, d.ID); err != nil {
				return err
			}
			if where != "" {
				if _, err := tx.Exec("UPDATE record SET state='pending'"+where, args...); err != nil {
					return err
				}
			}
			for _, r := range c.States {
				if _, err := tx.Exec("UPDATE record SET state=? WHERE id=?", r.State, r.ID); err != nil {
					return err
				}
			}
		}
		for _, t := range c.Tasks {
			if t.Data == "" {
				if _, err := tx.Exec("DELETE FROM task WHERE id=?", t.ID); err != nil {
					return err
				}
			} else if _, err := tx.Exec("INSERT INTO task(id,data) VALUES(?,?) ON CONFLICT(id) DO UPDATE SET data=excluded.data", t.ID, t.Data); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil || e.tasks == nil {
		return err
	}
	for _, t := range c.Tasks {
		if t.Data == "" {
			delete(e.tasks, t.ID)
		} else {
			e.tasks[t.ID] = t.Data
		}
	}
	if c.Device != nil {
		persons := e.device.Persons
		e.device = cloneDevice(*c.Device)
		e.device.Persons = persons
		if where != "" || len(c.States) > 0 {
			return e.loadRecords()
		}
	}
	return nil
}

func (s *Store) recoverBatch() error {
	path := filepath.Join(s.Root, "tmp", "batch.json")
	if b, err := os.ReadFile(path); err == nil {
		var undo []change
		if err = json.Unmarshal(b, &undo); err != nil {
			return err
		}
		if err = s.rollback(undo, path); err != nil {
			return err
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	trash := filepath.Join(s.Root, "trash")
	if err := s.restoreTrash(); err != nil {
		return err
	}
	files, err := os.ReadDir(trash)
	if err != nil {
		return err
	}
	for _, f := range files {
		if f.IsDir() && strings.HasPrefix(f.Name(), "deleted-") {
			s.purge(filepath.Join(trash, f.Name()))
		}
	}
	return nil
}
func (s *Store) purge(dir string) {
	s.cleanup.Go(func() { _ = os.RemoveAll(dir) })
}
func (s *Store) restoreTrash() error {
	pending := filepath.Join(s.Root, "trash", "pending")
	items, err := os.ReadDir(pending)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, item := range items {
		if !item.IsDir() || !validFolder(item.Name()) {
			return ErrInvalid
		}
		if err = os.Rename(filepath.Join(pending, item.Name()), filepath.Join(s.Root, "devices", item.Name())); err != nil {
			return err
		}
	}
	return os.Remove(pending)
}

// DeleteDevices is called after workers and MQTT sessions have stopped.
// The rename of the entire pending directory commits the deletion.
func (s *Store) DeleteDevices(ids []string) (err error) {
	s.gate.Lock()
	defer s.gate.Unlock()
	if s.closed || len(ids) == 0 {
		return ErrInvalid
	}
	selected := map[string]*entry{}
	for _, id := range ids {
		if s.devices[id] == nil || selected[id] != nil {
			return sql.ErrNoRows
		}
		selected[id] = s.devices[id]
	}
	trash := filepath.Join(s.Root, "trash")
	pending := filepath.Join(trash, "pending")
	if err = os.Mkdir(pending, 0700); err != nil {
		return err
	}
	defer func() {
		if err != nil {
			if restore := s.restoreTrash(); restore != nil {
				s.closed = true
				err = errors.Join(err, restore)
			}
		}
	}()
	for _, e := range selected {
		if err = s.detach(e); err != nil {
			return err
		}
		if err = os.Rename(filepath.Dir(e.path), filepath.Join(pending, e.folder())); err != nil {
			return err
		}
	}
	target, err := os.MkdirTemp(trash, "deleted-")
	if err != nil {
		return err
	}
	if err = os.Rename(pending, filepath.Join(target, "devices")); err != nil {
		return err
	}
	for id := range selected {
		delete(s.devices, id)
	}
	s.purge(target)
	return nil
}
