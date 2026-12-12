package main

import (
	"errors"
	"fmt"
	"time"
)

// This scenario only runs against the simulator process started by the lab.
func (s *simulator) verify(b *broker, ids []string) error {
	id := ids[0]
	if b.stats().Online < 3 {
		return errors.New("Online was not retried after a lost acknowledgment")
	}
	pic := picture()
	subject := fields{"customId": "probe"}
	var personID any
	checks := []struct {
		device, op string
		info       any
		code       any
		want       fields
	}{
		{id, "Versions", fields{}, "200", fields{"result": "ok"}},
		{id, "GetSysTime", fields{}, nil, fields{"result": "ok"}},
		{id, "GetMQTTconfig", fields{}, "200", fields{"ResumefromBreakpoint": "1"}},
		{id, "UpMQTTconfig", fields{"RecordUploadType": 3}, "462", fields{"result": "fail"}},
		{id, "GetMQTTconfig", fields{}, "200", fields{"RecordUploadType": "1"}},
		{id, "UpDoorconfig", fields{"FaceThreshold": 86}, "200", fields{"result": "ok"}},
		{id, "GetDoorconfig", fields{}, "200", fields{"FaceThreshold": "86"}},
		{id, "SearchPerson", subject, "464", fields{"personId": "0", "detail": "not people!"}},
		{id, "EditPerson", fields{"customId": "probe", "name": "first", "pic": pic}, "200", fields{"customId": "probe"}},
		{ids[1], "SearchPerson", subject, "464", fields{"result": "fail"}},
		{id, "EditPerson", fields{"customId": "probe", "name": "updated"}, "200", fields{"customId": "probe"}},
		{id, "QueryPerson", fields{}, "200", fields{"totalPersonNum": "1", "queryPersonNum": "1", "customId": "probe"}},
		{id, "SearchPerson", fields{"customId": "probe", "Picture": 1}, "200", fields{"name": "updated"}},
		{id, "SearchPersonList", fields{"name": "updated"}, float64(200), fields{"TotalPersonNum": float64(1), "PersonNum": float64(1)}},
		{id, "EditPersonsNew", []fields{{"customId": "probe", "name": "batch"}, {"customId": "missing"}}, "200", fields{"AddSucNum": "1", "AddErrNum": "1"}},
		{id, "QueryProgress", fields{}, "200", fields{"Status": "0"}},
	}
	for _, c := range checks {
		m, err := b.command(s.ctx, c.device, c.op, c.info, c.code)
		if err != nil {
			return err
		}
		for key, v := range c.want {
			if m.Info[key] != v {
				return fmt.Errorf("%s unexpected %s: %v", c.op, key, m.Info[key])
			}
		}
		if c.op == "EditPerson" {
			if personID == nil {
				personID = m.Info["personId"]
			}
			if personID == nil || personID != m.Info["personId"] {
				return errors.New("unstable personId")
			}
		}
		if c.op == "SearchPerson" && c.code == "200" && m.Pic != pic {
			return errors.New("photo lost on update")
		}
	}
	logEvent("checked", "person add, update, list, isolation, photo, partial batch")
	start := time.Now()
	if err := s.call("/recognize", fields{"deviceId": id, "customId": "probe", "status": 1, "similarity": 96, "direction": "entr", "picture": true}, nil); err != nil {
		return err
	}
	if err := waitUntil(s.ctx, 12*time.Second, "retry and PushAck-Ack", func() bool {
		c := b.stats()
		return c.Records >= 2 && c.Pictures >= 2 && c.PushReply >= 1
	}); err != nil {
		return err
	}
	var history struct {
		Total int
		Items []struct {
			Attempts int
			State    string
		}
	}
	if err := s.call("/records?deviceId="+id, nil, &history); err != nil {
		return err
	}
	if time.Since(start) < 2*time.Second || history.Total != 1 || len(history.Items) != 1 || history.Items[0].Attempts != 2 || history.Items[0].State != "acked" {
		return fmt.Errorf("expected a single acknowledged record after timeout and retry, got %+v", history)
	}
	if err := s.call("/recognize", fields{"deviceId": id, "customId": "", "status": 2, "picture": true, "pic": pic}, nil); err != nil {
		return err
	}
	if err := waitUntil(s.ctx, 12*time.Second, "snapshot", func() bool { return b.stats().Snapshots > 0 && b.stats().PushReply >= 2 }); err != nil {
		return err
	}
	for _, op := range []string{"ManualPushRecords", "ManualPushSnaps"} {
		now := time.Now()
		window := fields{"facesluiceId": id, "TimeS": now.Add(-time.Minute).Format("2006-01-02T15:04:05"), "TimeE": now.Add(time.Minute).Format("2006-01-02T15:04:05")}
		m, err := b.command(s.ctx, id, op, window, "200")
		if err != nil {
			return err
		}
		if fmt.Sprint(m.Info["RecordNum"]) != "1" {
			return fmt.Errorf("%s count is %v", op, m.Info["RecordNum"])
		}
		c := b.stats()
		if err := waitUntil(s.ctx, 10*time.Second, op, func() bool {
			a := b.stats()
			return op == "ManualPushRecords" && a.Records >= 3 || op == "ManualPushSnaps" && a.Snapshots >= 2
		}); err != nil {
			return fmt.Errorf("%w; starting counts %+v", err, c)
		}
	}
	if err := waitUntil(s.ctx, 5*time.Second, "manual replay acknowledgements", func() bool {
		c := b.stats()
		return c.Manual == 2 && c.PushReply == c.PushACK
	}); err != nil {
		return err
	}
	logEvent("checked", "online retry, delayed ack, record retry, snapshot, replay")
	baseline := b.stats()
	// Interrupt transport after a report has reached the platform but before an
	// acknowledgment can release it. The next session must resume this record.
	b.mu.Lock()
	b.policy.skipPush = baseline.Records + baseline.Snapshots + 1
	b.mu.Unlock()
	if err := s.call("/recognize", fields{"deviceId": id, "customId": "probe", "status": 1, "picture": false}, nil); err != nil {
		return err
	}
	if err := waitUntil(s.ctx, 5*time.Second, "unacknowledged record", func() bool { return b.stats().Dropped > baseline.Dropped }); err != nil {
		return err
	}
	client, ok := b.server.Clients.Get(id)
	if !ok {
		return errors.New("MQTT connection missing")
	}
	if err := client.Net.Conn.Close(); err != nil {
		return err
	}
	if err := waitUntil(s.ctx, 12*time.Second, "last will and reconnect", func() bool {
		c := b.stats()
		return c.LastWill > baseline.LastWill && c.Online > baseline.Online && c.Records >= baseline.Records+2 && c.PushReply > baseline.PushReply
	}); err != nil {
		return err
	}
	if err := s.await(2, 1, 100); err != nil {
		return err
	}
	// Kill the isolated process to exercise WAL recovery, keeping the same data directory.
	s.kill()
	if err := s.start(false); err != nil {
		return err
	}
	if err := s.await(2, 1, 100); err != nil {
		return err
	}
	m, err := b.command(s.ctx, id, "SearchPerson", fields{"customId": "probe", "Picture": 1}, "200")
	if err != nil {
		return err
	}
	if m.Info["name"] != "batch" || m.Pic != pic {
		return errors.New("person did not survive restart")
	}
	if _, err = b.command(s.ctx, id, "DelPerson", subject, "200"); err != nil {
		return err
	}
	if _, err = b.command(s.ctx, id, "DelPerson", subject, "464"); err != nil {
		return err
	}
	if _, err = b.command(s.ctx, id, "SearchPerson", subject, "464"); err != nil {
		return err
	}
	if err = s.call("/devices/action", fields{"ids": ids, "action": "stop"}, nil); err != nil {
		return err
	}
	if err = waitUntil(s.ctx, 8*time.Second, "clean MQTT disconnect", func() bool { return b.server.Info.Clone().ClientsConnected == 0 }); err != nil {
		return err
	}
	c := b.stats()
	if c.Invalid > 0 || c.Heartbeat == 0 || c.Dropped != 3 || c.Offline-c.LastWill < 2 {
		return fmt.Errorf("unexpected counts: %+v", c)
	}
	logEvent("checked", "last will, reconnect, process restart, persisted state, delete, shutdown")
	return nil
}
