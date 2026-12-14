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
	d, release, err := s.acquire(device)
	if err != nil {
		return Person{}, err
	}
	defer release()
	return readPerson(d.db.QueryRow("SELECT data FROM person WHERE custom=?", customID))
}
func (s *Store) PersonIDs(device string) ([]string, error) {
	d, release, err := s.acquire(device)
	if err != nil {
		return nil, err
	}
	defer release()
	rows, err := d.db.Query("SELECT custom FROM person ORDER BY num")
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
	d, release, err := s.acquire(device)
	if err != nil {
		return nil, 0, err
	}
	defer release()
	cond := " WHERE 1=1"
	var args []any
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
	if err := d.db.QueryRow("SELECT count(*) FROM person"+cond, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := d.db.Query("SELECT data FROM person"+cond+" ORDER BY num LIMIT ? OFFSET ?", append(args, limit, offset)...)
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
	d, release, err := s.acquire(device)
	if err != nil {
		return err
	}
	defer release()
	newCount := 0
	err = write(d.db, func(tx *sql.Tx) error {
		var seq int64
		var count int
		if err := tx.QueryRow("SELECT seq,persons FROM device").Scan(&seq, &count); err != nil {
			return err
		}
		stmt, err := tx.Prepare(`INSERT INTO person(custom,num,name,blob,updated,data) VALUES(?,?,?,?,?,?)
 ON CONFLICT(custom) DO UPDATE SET name=excluded.name,blob=excluded.blob,updated=excluded.updated,data=excluded.data`)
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
				old, err = readPerson(tx.QueryRow("SELECT data FROM person WHERE custom=?", p.CustomID))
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
				newCount++
				seq++
				p.PersonID = seq
			}
			if p.Name == "" {
				return errors.New("姓名不能为空")
			}
			if _, err = stmt.Exec(p.CustomID, p.PersonID, p.Name, p.Blob, now.UnixMilli(), JSON(p)); err != nil {
				return err
			}
		}
		return nil
	})

	if err == nil {
		d.meta.Lock()
		defer d.meta.Unlock()
		d.device.Persons += newCount
	}
	return err
}

func (s *Store) DeletePersons(device string, ids []string) error {
	d, release, err := s.acquire(device)
	if err != nil {
		return err
	}
	defer release()
	removed := 0
	err = write(d.db, func(tx *sql.Tx) error {
		for _, id := range ids {
			r, err := tx.Exec("DELETE FROM person WHERE custom=?", id)
			if err != nil {
				return err
			}
			n, err := r.RowsAffected()
			if err != nil {
				return err
			}
			if n == 0 && len(ids) == 1 {
				return sql.ErrNoRows
			}
			removed += int(n)
		}
		return nil
	})
	if err == nil {
		d.meta.Lock()
		defer d.meta.Unlock()
		d.device.Persons -= removed
	}
	return err
}

func (s *Store) DeleteAllPersons(device string) error { return s.clear(device, false) }
func (s *Store) ClearPersons(device string) error     { return s.clear(device, true) }
func (s *Store) clear(device string, history bool) error {
	d, release, err := s.acquire(device)
	if err != nil {
		return err
	}
	defer release()
	err = write(d.db, func(tx *sql.Tx) error {
		if _, err := tx.Exec("DELETE FROM person"); err != nil {
			return err
		}
		if history {
			_, err := tx.Exec("DELETE FROM record")
			return err
		}
		return nil
	})
	if err == nil {
		d.meta.Lock()
		defer d.meta.Unlock()
		d.device.Persons = 0
		if history {
			d.records, d.pending, d.recent = 0, 0, nil
		}
	}
	return err
}
