package terminal

import (
	"database/sql"
	"encoding/json"
	"errors"
	"net"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/eclipse/paho.mqtt.golang/packets"
	"github.com/ravenmk2/frt-simulator/internal/store"
)

// A loopback broker that inspects CONNECT, will, subscription and publishes.
// It never connects to any other service.
type peer struct {
	t    *testing.T
	conn net.Conn
	base string
}

func (p peer) read() packets.ControlPacket {
	p.t.Helper()
	if err := p.conn.SetReadDeadline(time.Now().Add(6 * time.Second)); err != nil {
		p.t.Fatal(err)
	}
	cp, err := packets.ReadPacket(p.conn)
	if err != nil {
		p.t.Fatal(err)
	}
	return cp
}

func (p peer) send(cp packets.ControlPacket) {
	p.t.Helper()
	if err := cp.Write(p.conn); err != nil {
		p.t.Fatal(err)
	}
}

func accept(t *testing.T, ln *net.TCPListener, d store.Device) peer {
	t.Helper()
	if err := ln.SetDeadline(time.Now().Add(6 * time.Second)); err != nil {
		t.Fatal(err)
	}
	conn, err := ln.Accept()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	p := peer{t, conn, strings.ReplaceAll(d.Config.Topic, "{ID}", d.ID)}
	c := p.read().(*packets.ConnectPacket)
	if c.ProtocolVersion != 4 || c.ClientIdentifier != d.ID || !c.CleanSession || c.Keepalive != 60 || c.WillTopic != d.Config.OnlineTopic || !c.WillFlag {
		t.Fatal("invalid CONNECT")
	}
	var will fields
	if json.Unmarshal(c.WillMessage, &will) != nil || will["operator"] != "Offline" || will["info"].(fields)["time"] != nil {
		t.Fatal(will)
	}
	p.send(packets.NewControlPacket(packets.Connack))
	s := p.read().(*packets.SubscribePacket)
	if len(s.Topics) != 1 || s.Topics[0] != p.base || s.Qoss[0] != 0 {
		t.Fatal(s)
	}
	sub := packets.NewControlPacket(packets.Suback).(*packets.SubackPacket)
	sub.MessageID, sub.ReturnCodes = s.MessageID, []byte{0}
	p.send(sub)
	p.receive(d.Config.OnlineTopic, "Online")
	return p
}

func (p peer) command(op string, info fields) {
	p.t.Helper()
	b, err := json.Marshal(command(op, info))
	if err != nil {
		p.t.Fatal(err)
	}
	msg := packets.NewControlPacket(packets.Publish).(*packets.PublishPacket)
	msg.TopicName, msg.Payload = p.base, b
	p.send(msg)
}

func (p peer) receive(topic, op string) fields {
	p.t.Helper()
	for {
		msg := p.read().(*packets.PublishPacket)
		var value fields
		if err := json.Unmarshal(msg.Payload, &value); err != nil {
			p.t.Fatal(err)
		}
		if value["operator"] == "HeartBeat" && op != "HeartBeat" {
			continue
		}
		if msg.TopicName != topic || msg.Retain || msg.Qos != 0 || value["operator"] != op {
			p.t.Fatalf("expected %s %s, got %s %s", topic, op, msg.TopicName, value["operator"])
		}
		return value
	}
}

func TestSession(t *testing.T) {
	m, d := fixture(t)
	ln, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	d.Config.Broker = "tcp://" + ln.Addr().String()
	d.Config.Heartbeat, d.Config.OnlineRetry, d.Config.AckTimeout, d.Config.Reconnect = 1, 1, 1, 1
	d.Config.Resume, d.Config.DoorMode, d.Config.RebootMs = true, 3, 1
	d.Config.Topic = "test/{ID}"
	if err = m.db.UpdateConfig(d.ID, d.Config); err != nil {
		t.Fatal(err)
	}
	m.Sync(d)
	p := accept(t, ln, d)
	on := fields{"facesluiceId": d.ID, "result": "ok"}
	p.command("Online-Ack", fields{"facesluiceId": "other", "result": "ok"})
	p.receive(d.Config.OnlineTopic, "Online")
	p.receive(d.Config.HeartbeatTopic, "HeartBeat")
	if m.Online(d.ID) {
		t.Fatal("wrong device accepted")
	}
	p.command("Online-Ack", on)
	p.command("EditPerson", fields{"customId": "A", "name": "demo", "pic": strings.Repeat("x", maxDownlink)})
	check(t, p.receive(p.base+"/Ack", "EditPerson-Ack"), "460")
	p.command("EditPerson", fields{"customId": "A", "name": "demo", "pic": photo(t)})
	check(t, p.receive(p.base+"/Ack", "EditPerson-Ack"), "200")
	r, err := m.Recognize(d.ID, store.Recognition{CustomID: "A", Status: 1})
	if err != nil {
		t.Fatal(err)
	}
	msg := p.receive(p.base+"/Rec", "RecPush")["info"].(fields)
	if msg["RecordID"] != text(r.ID) || msg["VerifyStatus"] != "22" || msg["pic"] == nil || msg["Sendintime"] != float64(1) {
		t.Fatal("incorrect first push")
	}
	p.command("PushAck", fields{"PushAckType": 2, "SnapOrRecordID": r.ID + 1})
	check(t, p.receive(p.base+"/Ack", "PushAck-Ack"), "469")
	retry := p.receive(p.base+"/Rec", "RecPush")["info"].(fields)
	if retry["RecordID"] != msg["RecordID"] || retry["Sendintime"] != float64(0) {
		t.Fatal("retry does not reference original record")
	}
	ack := fields{"PushAckType": "2", "SnapOrRecordID": msg["RecordID"], "openDoor": 1}
	p.command("PushAck", ack)
	check(t, p.receive(p.base+"/Ack", "PushAck-Ack"), "200")
	r2, err := m.Recognize(d.ID, store.Recognition{CustomID: "A", Status: 1})
	if err != nil {
		t.Fatal(err)
	}
	p.receive(p.base+"/Rec", "RecPush")
	ack["SnapOrRecordID"] = r2.ID
	for range 2 {
		p.command("PushAck", ack)
		check(t, p.receive(p.base+"/Ack", "PushAck-Ack"), "200")
	}
	msgs, _ := m.db.Messages(0, d.ID)
	count := 0
	for _, m := range msgs {
		if m.Operator == "Door" {
			count++
		}
		if strings.Contains(m.Payload, "base64") {
			t.Fatal("unsanitized traffic")
		}
	}
	if count != 1 {
		t.Fatalf("door events %d, expected 1", count)
	}
	if err = m.Replay(d.ID, 999999); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal(err)
	}
	if err = m.Replay(d.ID, r2.ID); err != nil {
		t.Fatal(err)
	}
	single := p.receive(p.base+"/Rec", "RecPush")["info"].(fields)
	if single["RecordID"] != text(r2.ID) || single["PushType"] != "2" || single["Sendintime"] != float64(0) {
		t.Fatal("single replay metadata")
	}
	if err = m.Replay(d.ID, r2.ID); !errors.Is(err, ErrBusy) {
		t.Fatal(err)
	}
	p.command("PushAck", ack)
	check(t, p.receive(p.base+"/Ack", "PushAck-Ack"), "200")

	_, err = m.Recognize(d.ID, store.Recognition{})
	if err != nil {
		t.Fatal(err)
	}
	snap := p.receive(p.base+"/Snap", "StrSnapPush")["info"].(fields)
	// Lose transport before the platform confirms this record.
	if err = p.conn.Close(); err != nil {
		t.Fatal(err)
	}
	p = accept(t, ln, d)
	p.command("Online-Ack", on)
	again := p.receive(p.base+"/Snap", "StrSnapPush")["info"].(fields)
	if again["SnapID"] != snap["SnapID"] {
		t.Fatal("missing persisted snapshot")
	}
	p.command("PushAck", fields{"PushAckType": 1, "SnapOrRecordID": again["SnapID"]})
	check(t, p.receive(p.base+"/Ack", "PushAck-Ack"), "200")
	p.command("ManualPushSnaps", fields{"TimeS": "2000-01-01T00:00:00", "TimeE": "2099-01-01T00:00:00"})
	check(t, p.receive(p.base+"/Ack", "ManualPushSnaps-Ack"), "200")
	replay := p.receive(p.base+"/Snap", "StrSnapPush")["info"].(fields)
	if replay["PushType"] != "2" || replay["SnapID"] != snap["SnapID"] {
		t.Fatal(replay)
	}
	p.command("PushAck", fields{"PushAckType": 1, "SnapOrRecordID": again["SnapID"]})
	check(t, p.receive(p.base+"/Ack", "PushAck-Ack"), "200")
	p.command("RebootDevice", fields{})
	check(t, p.receive(p.base+"/Ack", "RebootDevice-Ack"), "200")
	p.receive(d.Config.OnlineTopic, "Offline")
	p = accept(t, ln, d)
	m.Remove(d.ID)
	if m.Status(d.ID).State != "stopped" {
		t.Fatal("did not stop")
	}
	p.receive(d.Config.OnlineTopic, "Offline")
}

func TestMissingPhotoAndOverlappingManualReplay(t *testing.T) {
	m, d := fixture(t)
	ln, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	d.Config.Broker = "tcp://" + ln.Addr().String()
	d.Config.Resume, d.Config.DoorMode = true, 3
	if err = m.db.UpdateConfig(d.ID, d.Config); err != nil {
		t.Fatal(err)
	}
	_, err = m.db.UpsertPerson(d.ID, store.Person{CustomID: "probe", Name: "private"})
	if err != nil {
		t.Fatal(err)
	}
	first, err := m.Recognize(d.ID, store.Recognition{CustomID: "probe", Offline: true, Pic: photo(t)})
	if err != nil {
		t.Fatal(err)
	}
	// Simulate restoring a partial backup in the isolated test directory.
	path, err := m.db.BlobPath(first.Blob)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Remove(path); err != nil {
		t.Fatal(err)
	}
	m.Sync(d)
	p := accept(t, ln, d)
	p.command("Online-Ack", fields{"facesluiceId": d.ID, "result": "ok"})
	msg := p.receive(p.base+"/Rec", "RecPush")["info"].(fields)
	if _, present := msg["pic"]; present || msg["RecordID"] != text(first.ID) {
		t.Fatal("missing photo should only omit pic")
	}

	// While A awaits acknowledgement, B has not yet had its first send.
	// Neither should be eligible for a manual replay.
	second, err := m.Recognize(d.ID, store.Recognition{CustomID: "probe", Status: 1})
	if err != nil {
		t.Fatal(err)
	}
	p.command("ManualPushRecords", fields{"TimeS": "2000-01-01T00:00:00", "TimeE": "2099-01-01T00:00:00"})
	check(t, p.receive(p.base+"/Ack", "ManualPushRecords-Ack"), "466")
	p.command("PushAck", fields{"PushAckType": 2, "SnapOrRecordID": first.ID})
	check(t, p.receive(p.base+"/Ack", "PushAck-Ack"), "200")
	msg = p.receive(p.base+"/Rec", "RecPush")["info"].(fields)
	if msg["RecordID"] != text(second.ID) || msg["PushType"] != "0" || msg["Sendintime"] != float64(1) || msg["VerifyStatus"] != "22" {
		t.Fatal("lost live verification")
	}
	p.command("PushAck", fields{"PushAckType": 2, "SnapOrRecordID": second.ID, "openDoor": 1})
	check(t, p.receive(p.base+"/Ack", "PushAck-Ack"), "200")
	messages, _ := m.db.Messages(0, d.ID)
	var warning, door bool
	for _, e := range messages {
		if e.Direction != "event" {
			continue
		}
		switch e.Operator {
		case "PhotoUnavailable":
			warning = true
			if strings.Contains(e.Payload, first.Blob) || strings.Contains(e.Payload, "private") || strings.Contains(e.Payload, "probe") || strings.Contains(e.Payload, "sha256") {
				t.Fatal("sensitive data in warning")
			}
		case "Door":
			door = true
		}
	}
	if !warning || !door || !m.Online(d.ID) {
		t.Fatal("missing warning or live verification event")
	}
}
