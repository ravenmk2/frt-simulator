package store

import (
	"cmp"
	"database/sql"
	"encoding/json"
	"os"
	"slices"
	"sort"
	"time"
)

func (s *Store) SaveRecord(r Record) (Record, error) {
	return s.CommitRecord(r, nil)
}

func (s *Store) CommitRecord(r Record, progress *TaskProgress) (Record, error) {
	if r.Time.IsZero() {
		r.Time = time.Now()
	}
	if r.Blob != "" {
		s.blobMu.RLock()
		defer s.blobMu.RUnlock()
		path, e := s.BlobPath(r.Blob)
		if e != nil {
			return r, e
		}
		if _, e = os.Stat(path); e != nil {
			return r, e
		}
	}

	d, release, err := s.acquire(r.DeviceID)
	if err != nil {
		return r, err
	}
	defer release()
	r.ID, err = s.nextID("record")
	if err != nil {
		return r, err
	}
	err = write(d.db, func(tx *sql.Tx) error {
		_, err := tx.Exec("INSERT INTO record(id,kind,custom,name,blob,stamp,state,data) VALUES(?,?,?,?,?,?,?,?)", r.ID, r.Kind, r.CustomID, r.Name, r.Blob, r.Time.UnixMilli(), r.State, JSON(r))
		if err != nil || progress == nil {
			return err
		}
		return updateTask(tx, progress.ID, progress.Data)
	})
	if err != nil {
		return r, err
	}
	d.meta.Lock()
	defer d.meta.Unlock()
	if progress != nil {
		d.tasks[progress.ID] = progress.Data
	}
	d.records++
	if r.State == "pending" {
		d.pending++
	}
	if len(d.recent) == window {
		d.recent = d.recent[1:]
	}
	d.recent = append(d.recent, sample{r.ID, r.State, 0})
	s.logMu.Lock()
	s.recognized++
	s.logMu.Unlock()
	return r, nil
}

func (s *Store) MarkAck(device, kind string, id int64) error {
	now := time.Now().UnixMilli()
	return s.mark(device, id, "UPDATE record SET state='acked',latency=MAX(0,?-COALESCE(sent,?)) WHERE kind=? AND id=? AND state IN ('pending','sent','acked')", now, now, kind, id)
}
func (s *Store) MarkSent(device string, id int64, pending bool) error {
	state := "sent"
	if pending {
		state = "pending"
	}
	return s.mark(device, id, "UPDATE record SET state=CASE WHEN state='acked' THEN state ELSE ? END,attempts=attempts+1,sent=? WHERE id=?", state, time.Now().UnixMilli(), id)
}
func (s *Store) mark(device string, id int64, q string, args ...any) error {
	d, release, err := s.acquire(device)
	if err != nil {
		return err
	}
	defer release()
	i := sort.Search(len(d.recent), func(i int) bool { return d.recent[i].id >= id })
	inWindow := i < len(d.recent) && d.recent[i].id == id
	var old string
	if inWindow {
		old = d.recent[i].state
	} else if err = d.db.QueryRow("SELECT state FROM record WHERE id=?", id).Scan(&old); err != nil {
		return err
	}
	x := sample{id: id}
	if err = d.db.QueryRow(q+" RETURNING state,latency", args...).Scan(&x.state, &x.latency); err != nil {
		return err
	}
	d.meta.Lock()
	defer d.meta.Unlock()
	if old == "pending" {
		d.pending--
	}
	if x.state == "pending" {
		d.pending++
	}
	if inWindow {
		d.recent[i] = x
	}
	return nil
}

const recordFields = "SELECT data,id,state,attempts,latency FROM record"

func readRecord(row scanner) (Record, error) {
	var r Record
	var data string
	var id, latency int64
	var state string
	var attempts int
	if err := row.Scan(&data, &id, &state, &attempts, &latency); err != nil {
		return r, err
	}
	if err := json.Unmarshal([]byte(data), &r); err != nil {
		return r, err
	}
	r.ID = id
	r.State = state
	r.Attempts = attempts
	r.LatencyMs = latency
	return r, nil
}

func (s *Store) Record(device string, id int64) (Record, error) {
	d, release, err := s.acquire(device)
	if err != nil {
		return Record{}, err
	}
	defer release()
	return readRecord(d.db.QueryRow(recordFields+" WHERE id=?", id))
}
func (s *Store) FirstPending(device, kind string) (Record, error) {
	s.gate.RLock()
	defer s.gate.RUnlock()
	d := s.devices[device]
	if d == nil || s.closed {
		return Record{}, sql.ErrNoRows
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.pending == 0 {
		return Record{}, sql.ErrNoRows
	}
	if err := s.pin(d); err != nil {
		return Record{}, err
	}
	defer s.unpin(d)
	if kind == "" {
		return readRecord(d.db.QueryRow(recordFields + " WHERE state='pending' ORDER BY id LIMIT 1"))
	}
	return readRecord(d.db.QueryRow(recordFields+" WHERE kind=? AND state='pending' ORDER BY id LIMIT 1", kind))
}
func (s *Store) QueueRecordsFrom(device, kind string, from time.Time) error {
	d, release, err := s.acquire(device)
	if err != nil {
		return err
	}
	defer release()
	if _, err = d.db.Exec("UPDATE record SET state='pending' WHERE kind=? AND stamp>=?", kind, from.UnixMilli()); err != nil {
		return err
	}
	return d.loadRecords()
}
func (s *Store) RecordsByTime(device, kind string, from, to time.Time, offset, limit int) ([]Record, int, error) {
	d, release, err := s.acquire(device)
	if err != nil {
		return nil, 0, err
	}
	defer release()
	return d.recordPage(" WHERE kind=? AND state<>'pending' AND stamp BETWEEN ? AND ?", []any{kind, from.UnixMilli(), to.UnixMilli() + 999}, "id", offset, limit)
}
func (s *Store) Records(device, q string, offset, limit int) ([]Record, int, error) {
	cond := ""
	var args []any
	if q != "" {
		cond = " WHERE (instr(custom,?)>0 OR instr(name,?)>0)"
		args = []any{q, q}
	}
	if device != "" {
		d, release, err := s.acquire(device)
		if err != nil {
			return nil, 0, err
		}
		defer release()
		return d.recordPage(cond, args, "id DESC", offset, limit)
	}
	if offset < 0 || limit < 0 || offset+limit < offset {
		return nil, 0, ErrInvalid
	}
	// Merge only the newest offset+limit rows, skipping devices whose
	// newest ID cannot make the page. Never hold two leases simultaneously.
	s.gate.RLock()
	defer s.gate.RUnlock()
	if s.closed {
		return nil, 0, sql.ErrNoRows
	}
	total := 0
	out := []Record{}
	for _, e := range s.devices {
		items, n, err := s.pageCandidates(e, cond, args, offset+limit, out)
		if err != nil {
			return nil, 0, err
		}
		total += n
		if len(items) > 0 {
			out = append(out, items...)
			slices.SortFunc(out, func(a, b Record) int { return cmp.Compare(b.ID, a.ID) })
			out = out[:min(len(out), offset+limit)]
		}
	}
	return out[min(offset, len(out)):], total, nil
}
func (s *Store) pageCandidates(e *entry, cond string, args []any, n int, top []Record) ([]Record, int, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.records == 0 {
		return nil, 0, nil
	}
	if cond == "" && (n == 0 || len(top) == n && e.recent[len(e.recent)-1].id < top[n-1].ID) {
		return nil, e.records, nil
	}
	if err := s.pin(e); err != nil {
		return nil, 0, err
	}
	defer s.unpin(e)
	return e.recordPage(cond, args, "id DESC", 0, n)
}
func (d *entry) recordPage(cond string, args []any, order string, offset, limit int) ([]Record, int, error) {
	var total int
	if err := d.db.QueryRow("SELECT COUNT(*) FROM record"+cond, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	out := []Record{}
	if limit == 0 {
		return out, total, nil
	}
	rows, err := d.db.Query(recordFields+cond+" ORDER BY "+order+" LIMIT ? OFFSET ?", append(args, limit, offset)...)
	if err != nil {
		return nil, 0, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		r, e := readRecord(rows)
		if e != nil {
			return nil, 0, e
		}
		out = append(out, r)
	}
	return out, total, rows.Err()
}

// Messages are already redacted by the terminal. Retain a bounded window
// independently of the number and speed of subscribers.
const maxMessages = 2048

func (s *Store) AppendMessage(m Message) {
	if m.Time.IsZero() {
		m.Time = time.Now().UTC()
	}
	if m.Bytes <= 0 {
		m.Bytes = len(m.Payload)
	}
	if len(m.Payload) > 16384 {
		m.Payload = m.Payload[:16384] + "…"
	}
	s.logMu.Lock()
	defer s.logMu.Unlock()
	if len(s.messages) < maxMessages {
		s.messages = append(s.messages, m)
	} else {
		s.messages[s.sequence%maxMessages] = m
	}
	s.sequence++
	s.traffic += uint64(m.Bytes)
}
func (s *Store) Counters() (uint64, uint64, uint64) {
	s.logMu.Lock()
	defer s.logMu.Unlock()
	return s.sequence, s.traffic, s.recognized
}
func (s *Store) Messages(after uint64, id string) ([]Message, uint64) {
	s.logMu.Lock()
	defer s.logMu.Unlock()
	out := []Message{}
	for i := s.sequence; i > after && s.sequence-i < uint64(len(s.messages)) && len(out) < 100; i-- {
		m := s.messages[(i-1)%maxMessages]
		if id == "" || id == m.DeviceID {
			out = append(out, m)
		}
	}
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out, s.sequence
}
