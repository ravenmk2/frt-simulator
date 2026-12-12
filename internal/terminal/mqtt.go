package terminal

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"time"

	mqtt "github.com/eclipse/paho.mqtt.golang"
	"github.com/ravenmk2/frt-simulator/internal/store"
)

const networkTimeout = 5 * time.Second

// link owns all state specific to a single TCP connection. Only the event
// loop touches delivery and command state, including acknowledgements.
type link struct {
	*session
	db         *store.Store
	client     mqtt.Client
	base       string
	ctx        context.Context
	batch      sync.WaitGroup
	batchDone  chan fields
	busy       bool
	ready      bool
	readyAt    time.Time
	restart    bool
	inflight   map[string]delivery
	replay     map[string]*replay
	confirmed  map[string]int64
	catchingUp bool
}

func await(token mqtt.Token) error {
	if !token.WaitTimeout(networkTimeout) {
		return errors.New("MQTT timeout")
	}
	return token.Error()
}

func (s *session) connect() error {
	cfg := s.cfg()
	ctx, cancel := context.WithCancel(s.ctx)
	l := &link{session: s, db: s.manager.db, ctx: ctx, base: strings.ReplaceAll(cfg.Topic, "{ID}", s.id),
		batchDone: make(chan fields, 1), inflight: make(map[string]delivery),
		replay: make(map[string]*replay), confirmed: make(map[string]int64)}
	defer l.batch.Wait()
	defer cancel()

	type frame struct {
		data []byte
		size int
	}
	inbox := make(chan frame, 16)
	lost := make(chan error, 1)
	will, _ := json.Marshal(message("Offline", fields{"facesluiceId": s.id}))
	opt := mqtt.NewClientOptions().AddBroker(cfg.Broker).SetClientID(s.id).
		SetProtocolVersion(4).SetCleanSession(cfg.Clean).SetAutoReconnect(false).
		SetUsername(cfg.Username).SetPassword(cfg.Password).
		SetKeepAlive(time.Duration(cfg.KeepAlive)*time.Second).
		SetBinaryWill(cfg.OnlineTopic, will, cfg.QoS, false).
		SetWriteTimeout(networkTimeout).SetConnectTimeout(networkTimeout).
		SetConnectionLostHandler(func(_ mqtt.Client, err error) {
			select {
			case lost <- err:
			default:
			}
		})
	// Keep the Paho callback nonblocking. No worker is created per inbound
	// packet and a slow image download cannot exhaust the process.
	opt.SetDefaultPublishHandler(func(_ mqtt.Client, m mqtt.Message) {
		if m.Topic() != l.base {
			return
		}
		f := frame{data: m.Payload(), size: len(m.Payload())}
		if f.size > maxDownlink {
			// Retain only correlation fields for the protocol's 460 reply.
			var header struct {
				Operator  string `json:"operator"`
				MessageID string `json:"messageId"`
			}
			if err := json.Unmarshal(f.data, &header); err != nil || len(header.Operator) > 64 || len(header.MessageID) > 512 {
				s.reportError("MQTT message exceeds 1 MiB")
				return
			}
			f.data, _ = json.Marshal(header)
		}
		select {
		case inbox <- f:
		default:
			s.reportError("MQTT command queue full")
		}
	})
	l.client = mqtt.NewClient(opt)
	defer l.client.Disconnect(250)
	if err := await(l.client.Connect()); err != nil {
		return err
	}
	token := l.client.Subscribe(l.base, cfg.QoS, nil)
	if err := await(token); err != nil {
		return err
	}
	if sub, ok := token.(*mqtt.SubscribeToken); ok && sub.Result()[l.base] == 0x80 {
		return errors.New("MQTT subscription refused")
	}

	s.setState("waiting", "")
	defer func() {
		s.setState("connecting", "")
		if l.client.IsConnectionOpen() {
			_ = l.publish(cfg.OnlineTopic, message("Offline", fields{"facesluiceId": s.id, "time": s.now().Format(deviceTime)}))
		}
	}()
	if err := l.online(); err != nil {
		return err
	}
	retry := time.NewTicker(time.Duration(cfg.OnlineRetry) * time.Second)
	defer retry.Stop()
	beat := time.NewTicker(time.Duration(cfg.Heartbeat) * time.Second)
	defer beat.Stop()
	due := time.NewTimer(time.Hour)
	due.Stop()
	defer due.Stop()

	for !l.restart && ctx.Err() == nil {
		var out fields
		select {
		case <-ctx.Done():
			return nil
		case <-s.reboot:
			return nil
		case r := <-s.singleReplay:
			r.result <- l.queueOne(r.id)
		case err := <-lost:
			return err
		case <-retry.C:
			if err := l.online(); err != nil {
				return err
			}
		case <-beat.C:
			if err := l.publish(s.cfg().HeartbeatTopic, message("HeartBeat", fields{"facesluiceId": s.id, "time": s.now().Format(deviceTime)})); err != nil {
				return err
			}
		case f := <-inbox:
			var req fields
			if err := json.Unmarshal(f.data, &req); err != nil || text(req["operator"]) == "" || len(text(req["operator"])) > 64 {
				s.reportError("invalid MQTT command")
				continue
			}
			l.trace("in", l.base, req, f.size)
			if f.size > maxDownlink {
				out = failure(req, l.id, 460, "Data out of range")
				break
			}
			if req["operator"] == "Online-Ack" {
				info, _ := req["info"].(fields)
				if info["facesluiceId"] == s.id && info["result"] == "ok" && !l.ready {
					l.ready = true
					l.readyAt = s.now()
					s.setState("online", "")
					retry.Stop()
					signal(s.wake)
				}
				continue
			}
			if !pause(ctx, time.Duration(s.cfg().DelayMs)*time.Millisecond) {
				return nil
			}
			out = l.handle(req)
			if h := s.cfg().Heartbeat; h != cfg.Heartbeat {
				beat.Reset(time.Duration(h) * time.Second)
				cfg.Heartbeat = h
			}
		case out = <-l.batchDone:
			l.busy = false
		case <-due.C:
			signal(s.wake)
		case <-s.wake:
			if l.ready {
				if err := l.drain(due); err != nil {
					return err
				}
			}
		}
		if out != nil {
			if err := l.publish(l.base+"/Ack", out); err != nil {
				return err
			}
		}
	}
	return nil
}

func (l *link) online() error {
	c := l.cfg()
	return l.publish(c.OnlineTopic, message("Online", fields{
		"facesluiceId": l.id, "username": c.Username, "ip": c.IP, "facesname": l.name, "time": l.now().Format(deviceTime),
	}))
}

func (l *link) trace(direction, topic string, packet fields, n int) {
	l.db.AppendMessage(store.Message{Time: time.Now(), DeviceID: l.id, Topic: topic, Direction: direction,
		Operator: text(packet["operator"]), Payload: summary(packet, n), Bytes: n})
}

func (l *link) publish(topic string, packet fields) error {
	raw, err := json.Marshal(packet)
	if err != nil {
		return err
	}
	if err = await(l.client.Publish(topic, l.cfg().QoS, false, raw)); err != nil {
		return err
	}
	l.trace("out", topic, packet, len(raw))
	return nil
}
