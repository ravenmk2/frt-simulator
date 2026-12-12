package store

import (
	"database/sql"
	"encoding/json"
	"os"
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
	err := s.Write(func(tx *sql.Tx) error {
		res, err := tx.Exec("INSERT INTO records(device,kind,custom,name,blob,stamp,state,data) VALUES(?,?,?,?,?,?,?,?)", r.DeviceID, r.Kind, r.CustomID, r.Name, r.Blob, r.Time.UnixMilli(), r.State, JSON(r))
		if err != nil {
			return err
		}
		r.ID, err = res.LastInsertId()
		if err != nil || progress == nil {
			return err
		}
		res, err = tx.Exec("UPDATE tasks SET data=? WHERE id=? AND device=?", progress.Data, progress.ID, r.DeviceID)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n != 1 {
			return sql.ErrNoRows
		}
		return nil
	})
	if err != nil {
		return r, err
	}
	s.logMu.Lock()
	s.recognized++
	s.logMu.Unlock()
	return r, err
}
func (s *Store) MarkAck(device, kind string, id int64) error {
	res, err := s.Exec("UPDATE records SET state='acked',latency=MAX(0,?-COALESCE(sent,?)) WHERE device=? AND kind=? AND id=? AND state IN ('pending','sent','acked')", time.Now().UnixMilli(), time.Now().UnixMilli(), device, kind, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return sql.ErrNoRows
	}
	return nil
}
func (s *Store) MarkSent(id int64, pending bool) error {
	state := "sent"
	if pending {
		state = "pending"
	}
	_, err := s.Exec("UPDATE records SET state=CASE WHEN state='acked' THEN state ELSE ? END,attempts=attempts+1,sent=? WHERE id=?", state, time.Now().UnixMilli(), id)
	return err
}

const recordFields = "SELECT data,id,state,attempts,latency FROM records"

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
func (s *Store) FirstPending(device, kind string) (Record, error) {
	if kind == "" {
		return readRecord(s.QueryRow(recordFields+" WHERE device=? AND state='pending' ORDER BY id LIMIT 1", device))
	}
	return readRecord(s.QueryRow(recordFields+" WHERE device=? AND kind=? AND state='pending' ORDER BY id LIMIT 1", device, kind))
}
func (s *Store) QueueRecordsFrom(device, kind string, from time.Time) error {
	_, err := s.Exec("UPDATE records SET state='pending' WHERE device=? AND kind=? AND stamp>=?", device, kind, from.UnixMilli())
	return err
}
func (s *Store) RecordsByTime(device, kind string, from, to time.Time, offset, limit int) ([]Record, int, error) {
	return s.recordPage(" WHERE device=? AND kind=? AND state<>'pending' AND stamp BETWEEN ? AND ?", []any{device, kind, from.UnixMilli(), to.UnixMilli() + 999}, "id", offset, limit)
}
func (s *Store) Records(device, q string, offset, limit int) ([]Record, int, error) {
	cond := " WHERE 1=1"
	var args []any
	if device != "" {
		cond += " AND device=?"
		args = append(args, device)
	}
	if q != "" {
		cond += " AND (instr(custom,?)>0 OR instr(name,?)>0)"
		args = append(args, q, q)
	}
	return s.recordPage(cond, args, "id DESC", offset, limit)
}
func (s *Store) recordPage(cond string, args []any, order string, offset, limit int) ([]Record, int, error) {
	var total int
	if err := s.QueryRow("SELECT COUNT(*) FROM records"+cond, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	out := []Record{}
	if limit == 0 {
		return out, total, nil
	}
	rows, err := s.Query(recordFields+cond+" ORDER BY "+order+" LIMIT ? OFFSET ?", append(args, limit, offset)...)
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

func (s *Store) Record(device string, id int64) (Record, error) {
	return readRecord(s.QueryRow(recordFields+" WHERE device=? AND id=?", device, id))
}
