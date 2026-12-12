package terminal

import (
	"database/sql"
	"errors"
	"strconv"
	"time"

	"github.com/ravenmk2/frt-simulator/internal/store"
)

var ErrBusy = errors.New("设备正忙或该记录仍在等待上报确认")

type replayRequest struct {
	id     int64
	result chan error
}

// Replay submits one saved record to the same per-kind stream as manual
// MQTT replay. A successful return means accepted, not platform-confirmed.
func (m *Manager) Replay(device string, recordID int64) error {
	s := m.get(device)
	if s == nil || !m.Online(device) {
		return ErrOffline
	}
	request := replayRequest{id: recordID, result: make(chan error, 1)}
	select {
	case s.singleReplay <- request:
		return <-request.result
	case <-s.ctx.Done():
		return ErrOffline
	case <-time.After(time.Second):
		return ErrBusy
	}
}

func (l *link) queueOne(id int64) error {
	if !l.ready || l.ctx.Err() != nil {
		return ErrOffline
	}
	r, err := l.db.Record(l.id, id)
	if err != nil {
		return err
	}
	if !enabled(l.cfg(), r.Kind) {
		return errors.New("该类型记录的上传功能未开启")
	}
	if _, busy := l.inflight[r.Kind]; busy || l.replay[r.Kind] != nil || r.State == "pending" {
		return ErrBusy
	}
	l.replay[r.Kind] = &replay{total: 1, page: []store.Record{r}}
	signal(l.wake)
	return nil
}

// Each database has an independent stop-and-wait stream. Retry the same
// database ID, never create a second history entry for a retransmission.
type delivery struct {
	record   store.Record
	manual   bool
	deadline time.Time
	realtime bool
}

type replay struct {
	from, to      time.Time
	offset, total int
	page          []store.Record
}

func (l *link) manual(req, info fields) fields {
	kind := "rec"
	if req["operator"] == "ManualPushSnaps" {
		kind = "snap"
	}
	if !enabled(l.cfg(), kind) {
		return failure(req, l.id, 467, "Upload disabled")
	}
	if l.replay[kind] != nil {
		return failure(req, l.id, 410, "Replay busy")
	}
	from, err := localTime(info["TimeS"])
	if err != nil {
		return failure(req, l.id, 464, "Unknow TimeS")
	}
	to, err := localTime(info["TimeE"])
	if err != nil || to.Before(from) {
		return failure(req, l.id, 465, "Unknow TimeE")
	}
	page, total, err := l.db.RecordsByTime(l.id, kind, from, to, 0, 64)
	if err != nil || total == 0 {
		return failure(req, l.id, 466, "No matching records")
	}
	l.replay[kind] = &replay{from: from, to: to, total: total, page: page}
	signal(l.wake)
	return reply(req, l.id, fields{"RecordNum": text(total)})
}

func (l *link) next(kind string) (delivery, error) {
	if x := l.replay[kind]; x != nil {
		if len(x.page) == 0 {
			page, _, err := l.db.RecordsByTime(l.id, kind, x.from, x.to, x.offset, 64)
			if err != nil {
				return delivery{}, err
			}
			x.page = page
		}
		if len(x.page) != 0 {
			r := x.page[0]
			x.page = x.page[1:]
			x.offset++
			if x.offset >= x.total {
				delete(l.replay, kind)
			}
			return delivery{record: r, manual: true}, nil
		}
		delete(l.replay, kind)
	}
	r, err := l.db.FirstPending(l.id, kind)
	if err != nil {
		return delivery{}, err
	}
	// A process exit between committing and the first publish leaves a
	// zero-attempt row in the outbox. It still belongs to the old session.
	realtime := r.Attempts == 0 && number(r.Info["Sendintime"], 0) == 1 && !r.Time.Before(l.readyAt)
	if !realtime && r.Info != nil {
		r.Info["Sendintime"] = 0
	}
	return delivery{record: r, realtime: realtime}, nil
}

// Process at most one record per stream before yielding to incoming
// commands. No polling is needed when a device is idle.
func (l *link) drain(timer *time.Timer) error {
	c := l.cfg()
	var next time.Time
	for _, kind := range []string{"rec", "snap"} {
		if !enabled(c, kind) {
			continue
		}
		d, ok := l.inflight[kind]
		if !ok {
			var err error
			d, err = l.next(kind)
			if errors.Is(err, sql.ErrNoRows) {
				continue
			}
			if err != nil {
				return err
			}
		}
		if !time.Now().Before(d.deadline) {
			if ok {
				d.realtime = false
				d.record.Attempts++
			}
			if !d.manual && !d.realtime && c.Resume {
				l.catchingUp = true
			}
			msg, err := l.report(d.record, d.manual)
			if err != nil {
				return err
			}
			topic := l.base + "/Rec"
			if kind == "snap" {
				topic = l.base + "/Snap"
			}
			if err = l.publish(topic, msg); err != nil {
				return err
			}
			if err = l.db.MarkSent(d.record.ID, c.Resume); err != nil {
				return err
			}
			if !c.Resume {
				signal(l.wake)
				continue
			}
			d.deadline = time.Now().Add(time.Duration(c.AckTimeout) * time.Second)
			l.inflight[kind] = d
		}
		if next.IsZero() || d.deadline.Before(next) {
			next = d.deadline
		}
	}
	if !next.IsZero() {
		timer.Reset(time.Until(next))
	} else {
		timer.Stop()
		if c.Resume && l.catchingUp {
			l.catchingUp = false
			c.BeginTime = l.now().Format(deviceTime)
			return l.saveConfig(c)
		}
	}
	return nil
}

func (l *link) pushAck(req, info fields) fields {
	typ := number(info["PushAckType"], -1)
	if typ < 0 {
		return failure(req, l.id, 463, "can't find PushAckType param")
	}
	if typ != 1 && typ != 2 {
		return failure(req, l.id, 464, "PushAckType Error")
	}
	kind := "rec"
	if typ == 1 {
		kind = "snap"
	}
	id, err := strconv.ParseInt(text(info["SnapOrRecordID"]), 10, 64)
	if err != nil || id <= 0 {
		return failure(req, l.id, 465, "SnapOrRecordID Param Error")
	}
	c := l.cfg()
	if !c.Resume || !enabled(c, kind) {
		return failure(req, l.id, 466, "Resume or upload disabled")
	}
	if result, exists := info["result"]; exists && result != "ok" {
		return failure(req, l.id, 468, "SetItemPushed error")
	}
	ack := reply(req, l.id, fields{"PushAckType": text(typ), "SnapOrRecordID": text(id)})
	d, ok := l.inflight[kind]
	if !ok || d.record.ID != id {
		if l.confirmed[kind] == id {
			return ack
		}
		return failure(req, l.id, 469, "can not find SnapOrRecordID")
	}
	if err = l.db.MarkAck(l.id, kind, id); err != nil {
		return failure(req, l.id, 468, "SetItemPushed error")
	}
	delete(l.inflight, kind)
	l.confirmed[kind] = id
	// Approval is an event for this live verification only. A replay,
	// delayed duplicate or historical match must never open the door.
	if kind == "rec" && d.realtime && !d.manual && c.DoorMode == 3 && d.record.Status == 22 {
		if open := number(info["openDoor"], -1); open == 0 || open == 1 {
			l.doorEvent(open)
		}
	}
	signal(l.wake)
	return ack
}
