package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"time"
)

func readPerson(row scanner) (Person, error) {
	var p Person
	var data string
	if err := row.Scan(&data); err != nil {
		return p, err
	}
	return p, json.Unmarshal([]byte(data), &p)
}
func (s *Store) GetPerson(device, customID string) (Person, error) {
	return readPerson(s.QueryRow("SELECT data FROM people WHERE device=? AND custom=?", device, customID))
}
func (s *Store) PersonIDs(device string) ([]string, error) {
	rows, err := s.Query("SELECT custom FROM people WHERE device=? ORDER BY num", device)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	ids := []string{}
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}
func (s *Store) SearchPersons(device, q, from, to string, offset, limit int) ([]Person, int, error) {
	cond := " WHERE device=?"
	args := []any{device}
	if q != "" {
		cond += " AND (instr(name,?)>0 OR instr(custom,?)>0)"
		args = append(args, q, q)
	}
	for i, stamp := range []string{from, to} {
		if stamp == "" {
			continue
		}
		t, err := time.ParseInLocation(time.DateTime, strings.Replace(stamp, "T", " ", 1), time.Local)
		if err != nil {
			return nil, 0, err
		}
		if i == 0 {
			cond += " AND updated>=?"
		} else {
			cond += " AND updated<=?"
			t = t.Add(999 * time.Millisecond)
		}
		args = append(args, t.UnixMilli())
	}
	var total int
	if err := s.QueryRow("SELECT count(*) FROM people"+cond, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := s.Query("SELECT data FROM people"+cond+" ORDER BY num LIMIT ? OFFSET ?", append(args, limit, offset)...)
	if err != nil {
		return nil, 0, err
	}
	defer func() { _ = rows.Close() }()
	people := []Person{}
	for rows.Next() {
		p, err := readPerson(rows)
		if err != nil {
			return nil, 0, err
		}
		people = append(people, p)
	}
	return people, total, rows.Err()
}
func (s *Store) PreparePerson(p Person) (Person, error) {
	if strings.TrimSpace(p.CustomID) == "" || len(p.CustomID) > 48 || strings.ContainsAny(p.CustomID, ",\r\n") {
		return p, errors.New("人员编号须为 1 至 48 字节且不含逗号或换行")
	}
	if len(p.Name) > 256 {
		return p, errors.New("姓名不能超过 256 字节")
	}
	if p.Pic != "" || p.PicURI != "" {
		b, e := readImage(p.Pic, p.PicURI)
		if e != nil {
			return p, e
		}
		p.Blob, e = s.putBytes(b)
		if e != nil {
			return p, e
		}
	}
	p.Pic = ""
	p.PicURI = ""
	for k := range p.Info {
		if strings.EqualFold(k, "pic") || strings.EqualFold(k, "picURI") {
			delete(p.Info, k)
		}
	}
	return p, nil
}
func (s *Store) UpsertPerson(device string, p Person) (Person, error) {
	p, err := s.PreparePerson(p)
	if err != nil {
		return p, err
	}
	if p.Source == "" {
		p.Source = "mqtt"
	}
	people := []Person{p}
	err = s.PutPeople(device, people)
	return people[0], err
}

// PutPeople writes one device per transaction to avoid blocking recognitions
// for the entire fleet during a bulk import. The slice receives assigned IDs.
func (s *Store) PutPeople(device string, people []Person) error {
	s.blobMu.RLock()
	defer s.blobMu.RUnlock()
	checked := map[string]bool{}
	for _, p := range people {
		if p.Blob == "" || checked[p.Blob] {
			continue
		}
		path, err := s.BlobPath(p.Blob)
		if err != nil {
			return err
		}
		if _, err = os.Stat(path); err != nil {
			return err
		}
		checked[p.Blob] = true
	}
	return s.Write(func(tx *sql.Tx) error {
		var seq int64
		var count int
		if err := tx.QueryRow("SELECT seq,persons FROM devices WHERE id=?", device).Scan(&seq, &count); err != nil {
			return err
		}
		stmt, err := tx.Prepare(`INSERT INTO people(device,custom,num,name,blob,updated,data) VALUES(?,?,?,?,?,?,?)
 ON CONFLICT(device,custom) DO UPDATE SET name=excluded.name,blob=excluded.blob,updated=excluded.updated,data=excluded.data`)
		if err != nil {
			return err
		}
		defer func() { _ = stmt.Close() }()
		now := time.Now().UTC()
		seen := map[string]bool{}
		for i := range people {
			p := &people[i]
			if p.CustomID == "" || seen[p.CustomID] {
				return errors.New("人员编号为空或重复")
			}
			seen[p.CustomID] = true
			p.UpdatedAt = now
			var old Person
			if count != 0 {
				old, err = readPerson(tx.QueryRow("SELECT data FROM people WHERE device=? AND custom=?", device, p.CustomID))
				if err != nil && !errors.Is(err, sql.ErrNoRows) {
					return err
				}
			}
			if old.PersonID != 0 {
				p.PersonID = old.PersonID
				if p.Blob == "" {
					p.Blob = old.Blob
				}
				if p.Name == "" {
					p.Name = old.Name
				}
			} else {
				seq++
				p.PersonID = seq
			}
			if p.Name == "" {
				return errors.New("姓名不能为空")
			}
			if _, err = stmt.Exec(device, p.CustomID, p.PersonID, p.Name, p.Blob, now.UnixMilli(), JSON(p)); err != nil {
				return err
			}
		}
		return nil
	})
}
func (s *Store) DeletePersons(device string, ids []string) error {
	return s.Write(func(tx *sql.Tx) error {
		for _, id := range ids {
			r, err := tx.Exec("DELETE FROM people WHERE device=? AND custom=?", device, id)
			if err != nil {
				return err
			}
			if n, _ := r.RowsAffected(); n == 0 && len(ids) == 1 {
				return sql.ErrNoRows
			}
		}
		return nil
	})
}
func (s *Store) ClearPersons(device string) error {
	return s.Write(func(tx *sql.Tx) error {
		if _, e := tx.Exec("DELETE FROM people WHERE device=?", device); e != nil {
			return e
		}
		_, e := tx.Exec("DELETE FROM records WHERE device=?", device)
		return e
	})
}
