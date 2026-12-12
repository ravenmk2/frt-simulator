package main

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	paho "github.com/eclipse/paho.mqtt.golang"
)

func TestPlatform(t *testing.T) {
	b, err := startBroker(0, policy{skipOnline: 1, dropEvery: 2, delay: 25 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	defer b.close()
	if !strings.HasPrefix(b.url, "tcp://127.0.0.1:") {
		t.Fatal(b.url)
	}
	const id = "lab005"
	device := paho.NewClient(paho.NewClientOptions().AddBroker(b.url).SetClientID(id).SetProtocolVersion(4).SetAutoReconnect(false))
	wait := func(tok paho.Token) {
		t.Helper()
		if !tok.WaitTimeout(3*time.Second) || tok.Error() != nil {
			t.Fatal("MQTT", tok.Error())
		}
	}
	wait(device.Connect())
	defer device.Disconnect(100)
	down := make(chan envelope, 10)
	wait(device.Subscribe(prefix+id, 0, func(_ paho.Client, msg paho.Message) {
		var m envelope
		if err := json.Unmarshal(msg.Payload(), &m); err != nil {
			t.Error(err)
			return
		}
		down <- m
	}))
	send := func(topic, op, mid string, info fields) {
		t.Helper()
		info["facesluiceId"] = id
		body, _ := json.Marshal(fields{"operator": op, "messageId": mid, "code": "200", "info": info})
		wait(device.Publish(prefix+topic, 0, false, body))
	}
	take := func(op string) envelope {
		t.Helper()
		select {
		case m := <-down:
			if m.Operator != op {
				t.Fatalf("want %s, got %s", op, m.Operator)
			}
			return m
		case <-time.After(time.Second):
			t.Fatalf("timeout waiting for %s: %+v", op, b.stats())
			return envelope{}
		}
	}
	send("basic", "Online", "", fields{})
	if err := waitUntil(t.Context(), time.Second, "first Online", func() bool { return b.stats().Dropped == 1 }); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	send("basic", "Online", "", fields{})
	if take("Online-Ack").Info["result"] != "ok" || time.Since(start) < 25*time.Millisecond {
		t.Fatal("online response or delay")
	}
	send("heartbeat", "HeartBeat", "", fields{})
	send(id+"/Rec", "RecPush", "", fields{"RecordID": "47", "pic": "test"})
	m := take("PushAck")
	if m.Info["PushAckType"] != float64(2) || m.Info["SnapOrRecordID"] != "47" {
		t.Fatal(m)
	}
	send(id+"/Ack", "PushAck-Ack", m.MessageID, fields{"result": "ok"})
	send(id+"/Snap", "StrSnapPush", "", fields{"SnapID": 48})
	send(id+"/Snap", "StrSnapPush", "", fields{"SnapID": 48})
	m = take("PushAck")
	if m.Info["PushAckType"] != float64(1) || m.Info["SnapOrRecordID"] != float64(48) {
		t.Fatal(m)
	}
	send(id+"/Ack", "PushAck-Ack", m.MessageID, fields{"result": "ok"})
	cmd := make(chan error, 1)
	go func() { _, err := b.command(t.Context(), id, "Versions", fields{}, "200"); cmd <- err }()
	m = take("Versions")
	send(id+"/Ack", "Versions-Ack", "not-matching", fields{})
	send(id+"/Ack", "Versions-Ack", m.MessageID, fields{})
	if err := <-cmd; err != nil {
		t.Fatal(err)
	}
	want := counts{Online: 2, Heartbeat: 1, Records: 1, Snapshots: 2, Pictures: 1, PushACK: 2, PushReply: 2, Commands: 1, Dropped: 2}
	if got := b.stats(); got != want {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}

func TestStages(t *testing.T) {
	if s, err := parseStages("100:0:30s,1000:100:2h", 1000); err != nil || len(s) != 2 || s[1].Duration != 2*time.Hour {
		t.Fatal(s, err)
	}
	for _, bad := range []string{"0:0:1s", "11:50:1m", "1:-1:1h", "2:101:2s", "1:1:0", "1:1:2", "1:50"} {
		if _, err := parseStages(bad, 10); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
}
