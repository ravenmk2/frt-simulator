package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	mqtt "github.com/mochi-mqtt/server/v2"
	"github.com/mochi-mqtt/server/v2/hooks/auth"
	"github.com/mochi-mqtt/server/v2/listeners"
	"github.com/mochi-mqtt/server/v2/packets"
)

type fields = map[string]any

const prefix = "mqtt/face/"

type policy struct {
	delay                time.Duration
	dropEvery            int64
	skipOnline, skipPush int64
}

type counts struct {
	Online, Offline, LastWill, Heartbeat           int64
	Records, Snapshots, Pictures, Manual           int64
	PushACK, PushReply, Commands, Dropped, Invalid int64
}

type broker struct {
	server   *mqtt.Server
	url      string
	policy   policy
	sequence atomic.Uint64
	mu       sync.Mutex
	totals   counts
	waiting  map[string]chan envelope
	cancel   context.CancelFunc
}

type envelope struct {
	Operator  string
	MessageID string
	Code      any
	Info      fields
	Pic       string
}

func startBroker(port int, p policy) (*broker, error) {
	s := mqtt.New(&mqtt.Options{InlineClient: true, Logger: slog.New(slog.DiscardHandler)})
	if err := s.AddHook(new(auth.AllowHook), nil); err != nil {
		return nil, err
	}
	tcp := listeners.NewTCP(listeners.Config{ID: "lab", Address: fmt.Sprintf("127.0.0.1:%d", port)})
	if err := s.AddListener(tcp); err != nil {
		return nil, err
	}
	if err := s.Serve(); err != nil {
		_ = s.Close()
		return nil, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	b := &broker{server: s, url: "tcp://" + tcp.Address(), policy: p, waiting: make(map[string]chan envelope), cancel: cancel}
	for i, t := range []string{"basic", "heartbeat", "+/Ack", "+/Rec", "+/Snap"} {
		if err := s.Subscribe(prefix+t, i+1, func(_ *mqtt.Client, _ packets.Subscription, pk packets.Packet) { b.receive(ctx, pk) }); err != nil {
			b.close()
			return nil, err
		}
	}
	return b, nil
}

func (b *broker) close() { b.cancel(); _ = b.server.Close() }

func (b *broker) stats() counts {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.totals
}

func (b *broker) messageID() string { return fmt.Sprintf("lab-%d", b.sequence.Add(1)) }

func (b *broker) publish(id string, m envelope) error {
	obj := fields{"operator": m.Operator, "info": m.Info}
	if m.MessageID != "" {
		obj["messageId"] = m.MessageID
	}
	raw, err := json.Marshal(obj)
	if err != nil {
		return err
	}
	return b.server.Publish(prefix+id, raw, false, 0)
}

func (b *broker) receive(ctx context.Context, pk packets.Packet) {
	var m envelope
	if json.Unmarshal(pk.Payload, &m) != nil {
		b.invalid()
		return
	}
	id, _ := m.Info["facesluiceId"].(string)
	if id == "" || strings.ContainsAny(id, "/#+") || pk.Origin != id {
		b.invalid()
		return
	}
	path := strings.TrimPrefix(pk.TopicName, prefix)
	var response envelope
	b.mu.Lock()
	c := &b.totals
	switch {
	case path == id+"/Ack" && strings.HasSuffix(m.Operator, "-Ack"):
		if m.Operator == "PushAck-Ack" {
			if m.Info["result"] == "ok" {
				c.PushReply++
			} else {
				c.Invalid++
			}
		} else if ch := b.waiting[m.MessageID]; ch != nil {
			select {
			case ch <- m:
			default:
				c.Invalid++
			}
		}
	case path == "heartbeat" && m.Operator == "HeartBeat":
		c.Heartbeat++
	case path == "basic" && m.Operator == "Offline":
		c.Offline++
		if m.Info["time"] == nil {
			c.LastWill++
		}
	case path == "basic" && m.Operator == "Online":
		c.Online++
		if c.Online <= b.policy.skipOnline {
			c.Dropped++
			break
		}
		response = envelope{Operator: "Online-Ack", Info: fields{"facesluiceId": id, "result": "ok"}}
	case path == id+"/Rec" && m.Operator == "RecPush", path == id+"/Snap" && m.Operator == "StrSnapPush":
		kind, key := 2, "RecordID"
		if m.Operator == "RecPush" {
			c.Records++
		} else {
			c.Snapshots++
			kind, key = 1, "SnapID"
		}
		if pic, ok := m.Info["pic"].(string); ok && pic != "" {
			c.Pictures++
		}
		if m.Info["PushType"] == "2" {
			c.Manual++
		}
		if m.Info[key] == nil {
			c.Invalid++
			break
		}
		n := c.Records + c.Snapshots
		if n <= b.policy.skipPush || b.policy.dropEvery > 0 && n%b.policy.dropEvery == 0 {
			c.Dropped++
			break
		}
		c.PushACK++
		response = envelope{Operator: "PushAck", MessageID: b.messageID(), Info: fields{"PushAckType": kind, "SnapOrRecordID": m.Info[key]}}
	default:
		c.Invalid++
	}
	b.mu.Unlock()
	if response.Operator != "" {
		send := func() {
			if ctx.Err() == nil && b.publish(id, response) != nil {
				b.invalid()
			}
		}
		if b.policy.delay > 0 {
			time.AfterFunc(b.policy.delay, send)
		} else {
			send()
		}
	}
}

func (b *broker) invalid() { b.mu.Lock(); b.totals.Invalid++; b.mu.Unlock() }

// Match replies against both the caller's correlation ID and the device topic.
func (b *broker) command(ctx context.Context, id, op string, info, code any) (envelope, error) {
	mid := b.messageID()
	request := fields{"operator": op, "messageId": mid, "info": info}
	if rows, ok := info.([]fields); ok && op == "EditPersonsNew" {
		request["DataBegin"] = "BeginFlag"
		request["DataEnd"] = "EndFlag"
		request["PersonNum"] = len(rows)
	}
	raw, err := json.Marshal(request)
	if err != nil {
		return envelope{}, err
	}
	ch := make(chan envelope, 1)
	b.mu.Lock()
	b.waiting[mid] = ch
	b.totals.Commands++
	b.mu.Unlock()
	defer func() { b.mu.Lock(); delete(b.waiting, mid); b.mu.Unlock() }()
	if err := b.server.Publish(prefix+id, raw, false, 0); err != nil {
		return envelope{}, err
	}
	select {
	case r := <-ch:
		if r.Info["facesluiceId"] != id || r.Operator != op+"-Ack" || r.Code != code {
			return r, fmt.Errorf("%s: unexpected %s, device=%v code=%#v (want %#v)", op, r.Operator, r.Info["facesluiceId"], r.Code, code)
		}
		return r, nil
	case <-ctx.Done():
		return envelope{}, fmt.Errorf("%s: %w", op, ctx.Err())
	case <-time.After(10 * time.Second):
		return envelope{}, fmt.Errorf("%s timeout", op)
	}
}
