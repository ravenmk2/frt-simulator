package terminal

import (
	"errors"
	"math/rand/v2"
	"strconv"
	"time"

	"github.com/ravenmk2/frt-simulator/internal/store"
)

var ErrOffline = errors.New("设备未上线")
var ErrReset = errors.New("尚未到识别复位时间")

func enabled(c store.Config, kind string) bool {
	if kind == "snap" {
		return c.Stranger
	}
	return c.Upload != 0
}

func (m *Manager) Recognize(id string, req store.Recognition) (store.Record, error) {
	return m.recognize(id, req, false)
}

// Preview does not consume a record number, reserve a recognition interval,
// write a photo or enqueue a message. The real payload builder is shared.
func (m *Manager) Preview(id string, req store.Recognition) (map[string]any, error) {
	d, err := m.db.Device(id)
	if err != nil {
		return nil, err
	}
	r, err := m.prepare(id, d.Config, req, m.Online(id), false)
	if err != nil {
		return nil, err
	}
	picture := ""
	if r.Blob != "" || req.Pic != "" {
		picture = "data:image/jpeg;base64,<IMAGE>"
	}
	return reportPacket(r, d.Name, "<ID>", picture, false), nil
}

func (m *Manager) prepare(id string, cfg store.Config, req store.Recognition, online, remote bool) (store.Record, error) {
	var r store.Record
	if req.Time.IsZero() {
		req.Time = time.Now().Add(time.Duration(cfg.Offset) * time.Second)
	}
	if req.Direction == "" {
		req.Direction = cfg.Direction
	}
	if req.Direction != "exit" && req.Direction != "entr" && req.Direction != "unknow" || req.Similarity < 0 || req.Similarity > 100 {
		return r, store.ErrInvalid
	}
	switch req.Status {
	case 0, 1, 2, 22, 24:
	default:
		return r, store.ErrInvalid
	}

	var p store.Person
	if req.CustomID != "" {
		var err error
		p, err = m.db.GetPerson(id, req.CustomID)
		if err != nil {
			return r, err
		}
		if req.Similarity == 0 {
			req.Similarity = cfg.SimilarityMin + rand.Float64()*(cfg.SimilarityMax-cfg.SimilarityMin)
		}
	}
	r = store.Record{DeviceID: id, Kind: "rec", CustomID: p.CustomID, Name: p.Name, PersonID: p.PersonID, Type: p.Type, Status: req.Status,
		Similarity: req.Similarity, Direction: req.Direction, Time: req.Time, State: "local",
		Info: fields{"OpendoorWay": text(cfg.DoorMode), "otype": "1", "Sendintime": 0}}
	if online {
		r.Info["Sendintime"] = 1
	}
	if remote {
		r.Info["otype"] = "7"
	} else if p.CustomID == "" || cfg.DoorMode == 1 || req.Status == 0 && req.Similarity < cfg.Threshold {
		r.Kind, r.Status = "snap", 3
		r.PersonID, r.Name, r.CustomID, r.Type = 0, "", "", 0
	} else {
		if r.Status == 0 {
			switch {
			case p.Type == 1:
				r.Status = 2
			case !validAt(p, req.Time):
				r.Status = 24
			default:
				r.Status = 1
			}
		}
		if cfg.DoorMode == 3 && r.Status == 1 {
			r.Status = 22
		}
		for _, key := range []string{"idCard", "telnum1", "cardNum2", "RFIDCard"} {
			r.Info[key] = text(p.Info[key])
		}
	}
	picture := cfg.Upload == 1 || r.Kind == "snap"
	if req.Picture != nil {
		picture = *req.Picture
	}
	if picture {
		r.Blob = p.Blob
	}
	if enabled(cfg, r.Kind) {
		r.State = "pending"
	}
	return r, nil
}

func (m *Manager) recognize(id string, req store.Recognition, remote bool) (store.Record, error) {
	s := m.get(id)
	var cfg store.Config
	online := false
	if s != nil {
		s.mu.RLock()
		cfg, online = s.config, s.status.State == "online"
		s.mu.RUnlock()
	} else if req.Offline {
		d, err := m.db.Device(id)
		if err != nil {
			return store.Record{}, err
		}
		cfg = d.Config
	}
	if !online && !req.Offline {
		return store.Record{}, ErrOffline
	}
	r, err := m.prepare(id, cfg, req, online, remote)
	if err != nil {
		return r, err
	}
	if req.Pic != "" {
		blob, err := m.db.PutPhoto(req.Pic)
		if err != nil {
			return r, err
		}
		r.Blob = blob
	}

	if s != nil && !remote && (cfg.Reset > 0 || cfg.SnapReset > 0) {
		s.mu.Lock()
		gap := cfg.SnapReset
		if s.lastPerson == req.CustomID {
			gap = max(gap, cfg.Reset)
		}
		if time.Since(s.lastTime) < time.Duration(gap)*time.Second {
			s.mu.Unlock()
			return store.Record{}, ErrReset
		}
		s.lastTime, s.lastPerson = time.Now(), req.CustomID
		s.mu.Unlock()
	}
	// Wake only after the transaction commits. The queue contains no photos
	// or record copies; reconnect and process restart use the same outbox.
	saved, err := m.db.CommitRecord(r, req.Progress)
	if err == nil && saved.State == "pending" {
		if active := m.get(id); active != nil {
			signal(active.wake)
		}
	}
	return saved, err
}

func validAt(p store.Person, t time.Time) bool {
	start, e1 := localTime(p.Start)
	end, e2 := localTime(p.End)
	mode := number(p.Info["tempCardType"], 1)
	if mode == 2 || mode == 4 {
		clock := t.Local().Format(time.TimeOnly)
		return (e1 != nil || clock >= start.Format(time.TimeOnly)) && (e2 != nil || clock <= end.Format(time.TimeOnly))
	}
	return (e1 != nil || !t.Before(start)) && (e2 != nil || t.Before(end.Add(time.Second)))
}

func (l *link) report(r store.Record, manual bool) fields {
	pic, err := l.db.ReadPhoto(r.Blob)
	if err != nil {
		// A missing optional photo must not turn the first pending row into
		// a permanent reconnect loop. Never expose the filesystem error.
		pic = ""
		l.trace("event", l.base, message("PhotoUnavailable", fields{
			"kind": r.Kind, "id": text(r.ID), "detail": "记录照片读取失败，已省略图片",
		}), 0)
	}
	return reportPacket(r, l.name, text(r.ID), pic, manual)
}

func reportPacket(r store.Record, name, id, pic string, manual bool) fields {
	info := fields{
		"facesluiceId": r.DeviceID, "facesluiceName": name, "time": r.Time.Local().Format(deviceTime), "direction": r.Direction,
		"left": "158", "top": "426", "right": "672", "bottom": "946", "PushType": "0", "isNoMask": "0",
	}
	if manual {
		info["PushType"] = "2"
	}
	if pic != "" {
		info["pic"] = pic
	}
	if r.Kind == "snap" {
		info["SnapID"] = id
		return message("StrSnapPush", info)
	}
	info["RecordID"] = id
	info["customId"] = r.CustomID
	info["personId"] = text(r.PersonID)
	info["personName"] = r.Name
	info["VerifyStatus"] = text(r.Status)
	info["PersonType"] = text(r.Type)
	info["similarity1"] = strconv.FormatFloat(r.Similarity, 'f', 6, 64)
	info["similarity2"] = "0.000000"
	info["Sendintime"] = number(r.Info["Sendintime"], 0)
	if manual || r.Attempts > 0 {
		info["Sendintime"] = 0
	}
	info["OpendoorWay"] = text(r.Info["OpendoorWay"])
	info["otype"] = text(r.Info["otype"])
	info["telnum"] = text(r.Info["telnum1"])
	for _, key := range []string{"idCard", "cardNum2", "RFIDCard"} {
		info[key] = text(r.Info[key])
	}
	return message("RecPush", info)
}

func (l *link) unlock(req, info fields) fields {
	if l.cfg().DoorMode == 0 {
		return failure(req, l.id, 462, "remote opening disabled")
	}
	open := number(info["openDoor"], 1)
	if open != 0 && open != 1 {
		return failure(req, l.id, 462, "invalid openDoor")
	}
	if open == 1 {
		if _, err := l.manager.recognize(l.id, store.Recognition{Status: 1, Offline: true}, true); err != nil {
			return failure(req, l.id, 462, "record failed")
		}
	}
	l.doorEvent(open)
	return reply(req, l.id, fields{"openDoor": text(open), "uid": text(info["uid"])})
}

func (l *link) doorEvent(open int) {
	l.trace("event", l.base, message("Door", fields{"facesluiceId": l.id, "openDoor": text(open)}), 0)
}
