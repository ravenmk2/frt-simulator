package store

import (
	"bytes"
	"database/sql"
	"encoding/base64"
	"errors"
	"image"
	"image/jpeg"
	"os"
	"sync"
	"testing"
	"time"
)

func TestSharedPictures(t *testing.T) {
	root := t.TempDir()
	db, e := Open(root)
	if e != nil {
		t.Fatal(e)
	}
	defer func() { _ = db.Close() }()
	for _, id := range []string{"a", "b"} {
		if e = db.Write(func(tx *sql.Tx) error { return PutDevice(tx, Device{ID: id, Config: Defaults()}, false) }); e != nil {
			t.Fatal(e)
		}
	}
	var b bytes.Buffer
	if e = jpeg.Encode(&b, image.NewGray(image.Rect(0, 0, 8, 8)), nil); e != nil {
		t.Fatal(e)
	}
	pic := base64.StdEncoding.EncodeToString(b.Bytes())
	var group sync.WaitGroup
	for i := 0; i < 12; i++ {
		group.Go(func() {
			if _, e := db.PutPhoto(pic); e != nil {
				t.Error(e)
			}
		})
	}
	group.Wait()
	p, e := db.UpsertPerson("a", Person{CustomID: "x", Name: "one", Pic: pic})
	if e != nil {
		t.Fatal(e)
	}
	p2, e := db.UpsertPerson("b", Person{CustomID: "x", Name: "two", Pic: "data:image/jpeg;base64," + pic})
	if e != nil || p2.Blob != p.Blob {
		t.Fatal(p2, e)
	}
	path, _ := db.BlobPath(p.Blob)
	old := time.Now().Add(-2 * time.Hour)
	if e = os.Chtimes(path, old, old); e != nil {
		t.Fatal(e)
	}
	u, e := db.UpsertPerson("a", Person{CustomID: "x", Name: "update"})
	if e != nil || u.Blob != p.Blob || u.PersonID != p.PersonID {
		t.Fatal(u, e)
	}
	r, e := db.SaveRecord(Record{DeviceID: "a", Kind: "rec", Blob: u.Blob, State: "pending"})
	if e != nil {
		t.Fatal(e)
	}
	if e = db.MarkSent(r.ID, true); e != nil {
		t.Fatal(e)
	}
	if e = db.MarkAck("b", "rec", r.ID); !errors.Is(e, sql.ErrNoRows) {
		t.Fatal("cross-device acknowledgement")
	}
	if e = db.MarkAck("a", "rec", r.ID); e != nil {
		t.Fatal(e)
	}
	if _, e = db.FirstPending("a", "rec"); !errors.Is(e, sql.ErrNoRows) {
		t.Fatal(e)
	}
	if e = db.DeletePersons("a", []string{"x"}); e != nil {
		t.Fatal(e)
	}
	if e = db.ClearPersons("b"); e != nil {
		t.Fatal(e)
	}
	if s, e := db.Storage("gc"); e != nil || s.Blobs != 1 || s.Removed != 0 {
		t.Fatal(s, e)
	}
	if e = db.ClearPersons("a"); e != nil {
		t.Fatal(e)
	}
	if s, e := db.Storage("gc"); e != nil || s.Removed != 1 {
		t.Fatal(s, e)
	}
}
