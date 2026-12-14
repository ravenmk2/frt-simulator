package store

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"
)

func openLayout(t *testing.T, root string) *Store {
	t.Helper()
	s, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := s.Close(); err != nil {
			t.Error(err)
		}
	})
	return s
}
func createFleet(t *testing.T, s *Store, ids ...string) {
	t.Helper()
	var devices []Device
	for _, id := range ids {
		devices = append(devices, Device{ID: id, Config: Defaults()})
	}
	if err := s.ChangeDevices(true, func(map[string]Device) ([]Device, error) { return devices, nil }); err != nil {
		t.Fatal(err)
	}
}
func tableNames(t *testing.T, db *sql.DB, want string) {
	t.Helper()
	var got string
	if err := db.QueryRow("SELECT group_concat(name) FROM (SELECT name FROM sqlite_master WHERE type='table' ORDER BY name)").Scan(&got); err != nil || got != want {
		t.Fatalf("tables %s, want %s: %v", got, want, err)
	}
}
func TestIndependentFiles(t *testing.T) {
	root := t.TempDir()
	s := openLayout(t, root)
	createFleet(t, s, "FRT001", "frt001", "NUL")
	tableNames(t, s.DB, "device_group,sequence,session,template,user")
	tableNames(t, s.Audit, "audit")
	for _, id := range []string{"FRT001", "frt001", "NUL"} {
		e := s.devices[id]
		if id == "FRT001" && e.folder() != id || id != "FRT001" && e.folder() == id {
			t.Fatal(e.path)
		}
		tableNames(t, e.db, "device,person,record,task")
		p, err := s.UpsertPerson(id, Person{CustomID: "one", Name: id})
		if err != nil || p.PersonID != 1 {
			t.Fatal(p, err)
		}
	}
	tasks := []TaskRow{{Device: "FRT001", Data: `{"state":"running"}`}, {Device: "frt001", Data: `{"state":"paused"}`}}
	if err := s.ChangeTasks(tasks); err != nil {
		t.Fatal(err)
	}
	var prev int64
	for _, id := range []string{"FRT001", "frt001", "FRT001", "NUL"} {
		r, err := s.SaveRecord(Record{DeviceID: id, CustomID: "sample", Kind: "rec", State: "pending"})
		if err != nil || r.ID <= prev {
			t.Fatal(r, err)
		}
		prev = r.ID
	}
	if err := s.MarkSent("frt001", prev, false); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal("cross-device update", err)
	}
	if err := s.MarkSent("NUL", prev, false); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s = openLayout(t, root)
	if st := s.Snapshot(); st.Pending != 3 || st.Records != 4 || st.Success != 25 || st.Running != 1 {
		t.Fatal(st)
	}
	for _, q := range []string{"", "amp"} {
		rs, n, err := s.Records("", q, 1, 2)
		if err != nil || n != 4 || len(rs) != 2 || rs[0].ID != 3 || rs[1].ID != 2 {
			t.Fatal(rs, n, err)
		}
	}
	if _, err := s.Exec("PRAGMA query_only=ON"); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteDevices([]string{"FRT001"}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "devices", "FRT001")); !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if _, err := s.Exec("PRAGMA query_only=OFF"); err != nil {
		t.Fatal(err)
	}
	if len(s.Tasks()) != 1 || s.Snapshot().Records != 2 {
		t.Fatal(s.Tasks(), s.Snapshot())
	}
	if p, err := s.GetPerson("frt001", "one"); err != nil || p.Name != "frt001" {
		t.Fatal(p, err)
	}
	createFleet(t, s, "FRT001")
	if _, err := s.GetPerson("FRT001", "one"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal(err)
	}
	r, err := s.SaveRecord(Record{DeviceID: "FRT001", State: "pending"})
	if err != nil || r.ID <= prev {
		t.Fatal("reused ID", r, err)
	}
}

func TestInterruptedBatchAndDeletion(t *testing.T) {
	root := t.TempDir()
	s := openLayout(t, root)
	createFleet(t, s, "a", "b")
	r, err := s.SaveRecord(Record{DeviceID: "a", Kind: "rec", State: "acked"})
	if err != nil {
		t.Fatal(err)
	}
	d, err := s.Device("a")
	if err != nil {
		t.Fatal(err)
	}
	d.Config.Resume = true
	d.Config.BeginTime = time.Now().Add(-time.Hour).Format(time.DateTime)
	d.Name = "changed"
	c := change{Device: &d, Dir: "a"}
	undo, err := s.before(c)
	if err != nil {
		t.Fatal(err)
	}
	if err = saveJournal(filepath.Join(root, "tmp", "batch.json"), []change{undo}); err != nil {
		t.Fatal(err)
	}
	if err = s.execute(c, false); err != nil {
		t.Fatal(err)
	}
	if s.Snapshot().Pending != 1 {
		t.Fatal("replay was not queued")
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	s = openLayout(t, root)
	d, err = s.Device("a")
	if err != nil || d.Name != "a" || d.Config.Resume {
		t.Fatal(d, err)
	}
	if rec, err := s.Record("a", r.ID); err != nil || rec.State != "acked" {
		t.Fatal(rec, err)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	pending := filepath.Join(root, "trash", "pending")
	if err = os.Mkdir(pending, 0700); err != nil {
		t.Fatal(err)
	}
	if err = os.Rename(filepath.Join(root, "devices", "b"), filepath.Join(pending, "b")); err != nil {
		t.Fatal(err)
	}
	s = openLayout(t, root)
	if _, err = s.Device("b"); err != nil {
		t.Fatal("lost device on rollback", err)
	}
}

func TestBatchFailureAndLibrary(t *testing.T) {
	root := t.TempDir()
	s := openLayout(t, root)
	if _, err := s.Exec("INSERT INTO device_group VALUES('g','group')"); err != nil {
		t.Fatal(err)
	}
	createFleet(t, s, "a", "b")
	if _, err := s.devices["b"].db.Exec("CREATE TRIGGER reject BEFORE UPDATE ON device WHEN new.name='fail' BEGIN SELECT RAISE(ABORT, 'test'); END"); err != nil {
		t.Fatal(err)
	}
	update := func(name string) error {
		return s.ChangeDevices(false, func(all map[string]Device) ([]Device, error) {
			a, b := all["a"], all["b"]
			a.GroupID, b.GroupID = "g", "g"
			b.Name = name
			return []Device{a, b}, nil
		})
	}
	if err := update("fail"); err == nil {
		t.Fatal("batch should fail")
	}
	if d, err := s.Device("a"); err != nil || d.GroupID != "" {
		t.Fatal("partial commit", d, err)
	}
	if err := update("good"); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteLibrary(false, "g"); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s = openLayout(t, root)
	for _, id := range []string{"a", "b"} {
		if d, err := s.Device(id); err != nil || d.GroupID != "" {
			t.Fatal(d, err)
		}
	}
}

func TestLeaseBoundAndConcurrentStats(t *testing.T) {
	s, err := OpenWithLimit(t.TempDir(), 3)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	ids := []string{"a", "b", "c", "d", "e", "f"}
	createFleet(t, s, ids...)
	var wg sync.WaitGroup
	for i := range 10 {
		wg.Go(func() {
			for j := range 5 {
				id := ids[(i+j)%len(ids)]
				r, err := s.SaveRecord(Record{DeviceID: id, Kind: "rec", CustomID: fmt.Sprint(i), State: "pending"})
				if err != nil {
					t.Error(err)
					return
				}
				if err = s.MarkAck(id, "rec", r.ID); err != nil {
					t.Error(err)
					return
				}
				_ = s.Snapshot()
			}
		})
	}
	wg.Wait()
	if st := s.Snapshot(); st.Records != 50 || st.Pending != 0 || st.Success != 100 {
		t.Fatal(st)
	}
	if s.idle.Len() > cap(s.slots) {
		t.Fatal("connection limit exceeded", s.idle.Len())
	}
	rs, n, err := s.Records("", "", 0, 100)
	if err != nil || n != 50 || len(rs) != 50 {
		t.Fatal(err, n, len(rs))
	}
	if !slices.IsSortedFunc(rs, func(a, b Record) int { return int(b.ID - a.ID) }) {
		t.Fatal("unsorted records")
	}
}

func TestMissingDeviceBlocksGC(t *testing.T) {
	s := openLayout(t, t.TempDir())
	createFleet(t, s, "a", "b")
	hash, err := s.putBytes([]byte("test-blob"))
	if err != nil {
		t.Fatal(err)
	}
	path, err := s.BlobPath(hash)
	if err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-2 * time.Hour)
	if err = os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}
	d := s.devices["b"]
	if err = s.detach(d); err != nil {
		t.Fatal(err)
	}
	if err = os.Rename(d.path, d.path+".away"); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Storage("gc"); err == nil {
		t.Fatal("GC accepted an unreadable device")
	}
	if _, err = os.Stat(path); err != nil {
		t.Fatal("deleted file after incomplete scan", err)
	}
	if _, err = os.Stat(d.path); !os.IsNotExist(err) {
		t.Fatal("recreated missing database", err)
	}
}

func TestTaskBatchMoveAndProgress(t *testing.T) {
	root := t.TempDir()
	s := openLayout(t, root)
	createFleet(t, s, "a", "b")
	jobs := []TaskRow{{Device: "a", Data: "{}"}, {Device: "b", Data: "{}"}}
	if err := s.ChangeTasks(jobs); err != nil {
		t.Fatal(err)
	}
	first := jobs[0]
	first.Device = "b"
	first.Data = `{"state":"running"}`
	if err := s.ChangeTasks([]TaskRow{first}); err != nil {
		t.Fatal(err)
	}
	progress := &TaskProgress{ID: first.ID, Data: `{"state":"done"}`}
	if _, err := s.CommitRecord(Record{DeviceID: "a", Kind: "rec", State: "pending"}, progress); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal(err)
	}
	if _, err := s.CommitRecord(Record{DeviceID: "b", Kind: "rec", State: "pending"}, progress); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s = openLayout(t, root)
	list := s.Tasks()
	if len(list) != 2 || list[1].Device != "b" || list[1].Data != progress.Data || list[1].ID != first.ID {
		t.Fatal(list)
	}
	if snap := s.Snapshot(); snap.Running != 0 || snap.Records != 1 || snap.Pending != 1 {
		t.Fatal(snap)
	}
}

func TestEmptyDatabaseRejected(t *testing.T) {
	for _, file := range []string{"simulator.db", "audit.db", "devices/a/device.db"} {
		t.Run(file, func(t *testing.T) {
			root := t.TempDir()
			s := openLayout(t, root)
			createFleet(t, s, "a")
			if err := s.Close(); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(root, file)
			if err := os.Truncate(path, 0); err != nil {
				t.Fatal(err)
			}
			if reopened, err := Open(root); err == nil {
				_ = reopened.Close()
				t.Fatal("accepted empty database")
			}
			if info, err := os.Stat(path); err != nil || info.Size() != 0 {
				t.Fatal("empty database was replaced", err)
			}
		})
	}
}
