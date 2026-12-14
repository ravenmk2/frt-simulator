package store

import (
	"cmp"
	"database/sql"
	"slices"
)

type TaskRow struct {
	ID     int64
	Device string
	Data   string
}

func (e *entry) loadTasks() error {
	rows, err := e.db.Query("SELECT id,data FROM task")
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	e.tasks = map[int64]string{}
	for rows.Next() {
		var id int64
		var data string
		if err = rows.Scan(&id, &data); err != nil {
			return err
		}
		e.tasks[id] = data
	}
	return rows.Err()
}
func (s *Store) Tasks() []TaskRow {
	s.gate.RLock()
	defer s.gate.RUnlock()
	var out []TaskRow
	for _, e := range s.devices {
		e.meta.RLock()
		for id, data := range e.tasks {
			out = append(out, TaskRow{id, e.device.ID, data})
		}
		e.meta.RUnlock()
	}
	slices.SortFunc(out, func(a, b TaskRow) int { return cmp.Compare(b.ID, a.ID) })
	return out
}
func (s *Store) ChangeTasks(rows []TaskRow) error {
	s.gate.Lock()
	defer s.gate.Unlock()
	owners := map[int64]string{}
	for device, e := range s.devices {
		for id := range e.tasks {
			owners[id] = device
		}
	}
	grouped := map[string][]TaskRow{}
	seen := map[int64]bool{}
	for i := range rows {
		r := &rows[i]
		if s.devices[r.Device] == nil {
			return sql.ErrNoRows
		}
		if r.ID == 0 {
			if r.Data == "" {
				return ErrInvalid
			}
			id, err := s.nextID("task")
			if err != nil {
				return err
			}
			r.ID = id
		} else {
			prev, ok := owners[r.ID]
			if !ok {
				return sql.ErrNoRows
			}
			if prev != r.Device {
				grouped[prev] = append(grouped[prev], TaskRow{ID: r.ID, Device: prev})
			}
		}
		if seen[r.ID] {
			return ErrInvalid
		}
		seen[r.ID] = true
		grouped[r.Device] = append(grouped[r.Device], *r)
	}
	var plan []change
	for device, items := range grouped {
		plan = append(plan, change{Dir: s.devices[device].folder(), Tasks: items})
	}
	return s.apply(plan)
}

type taskWriter interface {
	Exec(string, ...any) (sql.Result, error)
}

func updateTask(db taskWriter, id int64, data string) error {
	res, err := db.Exec("UPDATE task SET data=? WHERE id=?", data, id)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return sql.ErrNoRows
	}
	return nil
}
func (s *Store) SaveTask(device string, id int64, data string) error {
	e, release, err := s.acquire(device)
	if err != nil {
		return err
	}
	defer release()
	if err = updateTask(e.db, id, data); err != nil {
		return err
	}
	e.meta.Lock()
	e.tasks[id] = data
	e.meta.Unlock()
	return nil
}
