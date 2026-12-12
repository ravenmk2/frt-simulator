package terminal

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/base64"
	"errors"
	"image"
	"image/jpeg"
	"strings"
	"testing"
	"time"

	"github.com/ravenmk2/frt-simulator/internal/store"
)

func fixture(t *testing.T) (*Manager, store.Device) {
	t.Helper()
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	})
	d := store.Device{ID: "sim1", Name: "gate", Enabled: true, Config: store.Defaults()}
	if err = db.Write(func(tx *sql.Tx) error { return store.PutDevice(tx, d, false) }); err != nil {
		t.Fatal(err)
	}
	m := New(db, 100)
	t.Cleanup(m.Close)
	return m, d
}

func testLink(t *testing.T) *link {
	m, d := fixture(t)
	s := &session{manager: m, id: d.ID, name: d.Name, config: d.Config, wake: make(chan struct{}, 1)}
	return &link{session: s, db: m.db, ctx: context.Background(), batchDone: make(chan fields, 1), inflight: map[string]delivery{}, replay: map[string]*replay{}, confirmed: map[string]int64{}}
}

func photo(t *testing.T) string {
	t.Helper()
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, image.NewGray(image.Rect(0, 0, 8, 8)), nil); err != nil {
		t.Fatal(err)
	}
	return "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(buf.Bytes())
}

func command(op string, info any) fields {
	return fields{"operator": op, "messageId": "correlation", "info": info}
}

func batch(op string, info any, n int) fields {
	req := command(op, info)
	req["DataBegin"], req["DataEnd"], req["PersonNum"] = "BeginFlag", "EndFlag", n
	return req
}

func check(t *testing.T, r fields, code any) fields {
	t.Helper()
	if r["code"] != code || r["messageId"] != "correlation" {
		t.Fatalf("unexpected %v code %v (want %v)", r["operator"], r["code"], code)
	}
	return r["info"].(fields)
}

func TestPeopleAndBatch(t *testing.T) {
	l := testLink(t)
	id := fields{"customId": "p1"}
	check(t, l.handle(command("EditPerson", id)), "471")
	input := fields{"customId": "p1", "name": "Alpha", "pic": photo(t), "gender": 1}
	p := check(t, l.handle(command("EditPerson", input)), "200")
	if p["personId"] != "1" {
		t.Fatal(p)
	}
	re := check(t, l.handle(command("EditPerson", fields{"customId": "p1", "name": "Beta"})), "200")
	if re["personId"] != p["personId"] {
		t.Fatal(re)
	}
	out := l.handle(command("SearchPerson", fields{"customId": "p1", "Picture": 1}))
	if check(t, out, "200")["name"] != "Beta" || out["pic"] != input["pic"] {
		t.Fatal("lost update or photo")
	}
	check(t, l.handle(command("SearchPerson", fields{"customId": "p1", "facesluiceId": "other"})), "465")
	q := check(t, l.handle(command("QueryPerson", fields{})), "200")
	if q["totalPersonNum"] != "1" || q["customId"] != "p1" {
		t.Fatal(q)
	}
	list := check(t, l.handle(command("SearchPersonList", fields{"name": "Bet", "gender": 1, "RequestCount": 1})), 200)
	if list["TotalPersonNum"] != 1 || list["PersonNum"] != 1 || list["result"] != nil {
		t.Fatal(list)
	}
	check(t, l.handle(command("SearchPersonList", fields{"name": "Bet", "gender": 0})), "466")
	items := []any{id, fields{"customId": "p2"}}
	check(t, l.handle(batch("EditPersonsNew", items, 1)), "417")
	if l.handle(batch("EditPersonsNew", items, 2)) != nil {
		t.Fatal("expected deferred batch reply")
	}
	if check(t, l.handle(command("QueryProgress", fields{})), "200")["Status"] != "3" {
		t.Fatal("batch not busy")
	}
	check(t, l.handle(command("DelPerson", id)), "410")
	l.batch.Wait()
	result := check(t, <-l.batchDone, "200")
	l.busy = false
	if result["AddSucNum"] != "1" || result["AddErrNum"] != "1" {
		t.Fatal(result)
	}
	result = check(t, l.handle(batch("DeletePersons", fields{"customId": []any{"p1", "p2"}}, 2)), "200")
	if result["DelSucNum"] != "1" || result["DelErrNum"] != "1" {
		t.Fatal(result)
	}
	for _, op := range []string{"DelPerson", "SearchPerson"} {
		out := check(t, l.handle(command(op, id)), "464")
		if out["personId"] != "0" || out["customId"] != "p1" || out["detail"] != "not people!" {
			t.Fatal(out)
		}
	}
	check(t, l.handle(command("DeleteAllPerson", fields{})), "463")
	check(t, l.handle(command("DeleteAllPerson", fields{"deleteall": 1})), "200")
	if !l.restart {
		t.Fatal("clear must reboot")
	}
}

func TestDeviceConfiguration(t *testing.T) {
	l := testLink(t)
	check(t, l.handle(command("UpDoorconfig", fields{"OpendoorWay": 3})), "462")
	check(t, l.handle(command("SetSysTime", fields{"SysTime": "2025-01-02T03:04:05"})), "200")
	read := check(t, l.handle(command("GetSysTime", fields{})), nil)
	if !strings.HasPrefix(text(read["SysTime"]), "2025-01-02 03:04:") {
		t.Fatal(read)
	}
	check(t, l.handle(command("UpMQTTconfig", fields{"ResumefromBreakpoint": 1, "StrangerUploadType": 1, "RecordUploadType": 0})), "463")
	cfg := fields{"KeepAliveInterval": "120", "Direction": 1, "ResumefromBreakponit": "1", "RecordUploadType": "2", "BeginTime": "2025-01-01T01:02:03"}
	check(t, l.handle(command("UpMQTTconfig", cfg)), "200")
	info := check(t, l.handle(command("GetMQTTconfig", fields{})), "200")
	if info["ResumefromBreakpoint"] != "1" || info["BeginTime"] != "2025-01-01 01:02:03" || !l.restart {
		t.Fatal(info)
	}
	check(t, l.handle(command("Unlock", fields{})), "462")
	check(t, l.handle(command("UpDoorconfig", fields{"OpendoorWay": 3})), "200")
	check(t, l.handle(command("UpMQTTconfig", fields{"RecordUploadType": 0})), "462")
	check(t, l.handle(command("UpMQTTconfig", fields{"ResumefromBreakpoint": 0})), "462")
	check(t, l.handle(command("UpDoorconfig", fields{"OpendoorWay": 2, "VerifyMode": "25", "FaceThreshold": 90})), "200")
	check(t, l.handle(command("Unlock", fields{"openDoor": 1})), "200")
	d, err := l.db.Device(l.id)
	if err != nil || d.Config.DoorMode != 2 || d.Config.KeepAlive != 120 || d.Config.Direction != "exit" {
		t.Fatal(err)
	}
	r, err := l.db.FirstPending(l.id, "rec")
	if err != nil || r.Info["otype"] != "7" {
		t.Fatal(r, err)
	}
}

func TestOfflineRecognition(t *testing.T) {
	l := testLink(t)
	m := l.manager
	cfg := l.cfg()
	cfg.DoorMode = 3
	cfg.Resume = true
	if err := l.saveConfig(cfg); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		id    string
		ptype int
		start string
		want  int
	}{
		{"normal", 0, "", 22}, {"black", 1, "", 2}, {"later", 0, "2099-12-31 12:00:00", 24},
	} {
		_, err := l.db.UpsertPerson(l.id, store.Person{CustomID: tc.id, Type: tc.ptype, Name: tc.id, Start: tc.start})
		if err != nil {
			t.Fatal(err)
		}
		rec, err := m.Recognize(l.id, store.Recognition{CustomID: tc.id, Offline: true, Similarity: 99})
		if err != nil || rec.Status != tc.want || rec.State != "pending" || rec.Info["Sendintime"] != 0 {
			t.Fatal(rec, err)
		}
	}
	if _, err := m.Recognize(l.id, store.Recognition{}); !errors.Is(err, ErrOffline) {
		t.Fatal(err)
	}
	r, err := m.Recognize(l.id, store.Recognition{CustomID: "normal", Offline: true, Similarity: 10})
	if err != nil || r.Kind != "snap" || r.CustomID != "" {
		t.Fatal(r, err)
	}
	window := fields{"TimeS": "2001-01-01T00:00:00", "TimeE": "2099-01-01T00:00:00"}
	check(t, l.handle(command("ManualPushSnaps", window)), "466")
	check(t, l.handle(command("ManualPushRecords", window)), "466")
	first, err := l.db.FirstPending(l.id, "rec")
	if err != nil {
		t.Fatal(err)
	}
	if err = l.db.MarkAck(l.id, "rec", first.ID); err != nil {
		t.Fatal(err)
	}
	match := check(t, l.handle(command("ManualPushRecords", window)), "200")
	if match["RecordNum"] != "1" {
		t.Fatal("manual replay included pending records", match)
	}
	d, err := l.next("rec")
	if err != nil || !d.manual || d.realtime || d.record.ID != first.ID {
		t.Fatal(d, err)
	}
	start, err := localTime("2025-01-01T6:00:00")
	if err != nil || start.Hour() != 6 {
		t.Fatal(start, err)
	}
}

func TestRedact(t *testing.T) {
	out := summary(command("EditPerson", fields{"pic": "private", "name": "private", "picURI": "private", "IDCard": "private", "password": "private", "other": strings.Repeat("x", 1024)}), 512)
	if strings.Contains(out, "private") || !strings.Contains(out, "correlation") {
		t.Fatal(out)
	}
	_, err := localTime(time.Now().Format(time.RFC3339))
	if err != nil {
		t.Fatal(err)
	}
}

func TestPreviewWithoutWrites(t *testing.T) {
	m, d := fixture(t)
	if _, err := m.db.UpsertPerson(d.ID, store.Person{CustomID: "one", Name: "demo"}); err != nil {
		t.Fatal(err)
	}
	req := store.Recognition{CustomID: "one", Status: 1, Similarity: 95, Pic: photo(t), Time: time.Now()}
	packet, err := m.Preview(d.ID, req)
	if err != nil {
		t.Fatal(err)
	}
	info := packet["info"].(fields)
	if packet["operator"] != "RecPush" || info["RecordID"] != "<ID>" || info["pic"] != "data:image/jpeg;base64,<IMAGE>" || info["personName"] != "demo" {
		t.Fatal(info)
	}
	packet, err = m.Preview(d.ID, store.Recognition{})
	if err != nil || packet["operator"] != "StrSnapPush" || packet["info"].(fields)["SnapID"] != "<ID>" {
		t.Fatal(packet, err)
	}
	if _, count, err := m.db.Records(d.ID, "", 0, 0); err != nil || count != 0 {
		t.Fatal(count, err)
	}
	if seq, _, _ := m.db.Counters(); seq != 0 {
		t.Fatal("preview published a message")
	}
	if err = m.Replay(d.ID, 1); !errors.Is(err, ErrOffline) {
		t.Fatal(err)
	}
}
