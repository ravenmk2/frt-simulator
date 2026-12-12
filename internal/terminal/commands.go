package terminal

import (
	"maps"
	"os"
	"slices"
	"time"

	"github.com/ravenmk2/frt-simulator/internal/store"
)

var buildTime = func() string {
	path, err := os.Executable()
	if err == nil {
		if stat, err := os.Stat(path); err == nil {
			return stat.ModTime().Format(deviceTime)
		}
	}
	return time.Now().Format(deviceTime)
}()

func (l *link) handle(req fields) fields {
	op := text(req["operator"])
	info, _ := req["info"].(fields)
	if info == nil && op != "EditPersonsNew" {
		return failure(req, l.id, 462, "Parameter error")
	}
	if id := text(info["facesluiceId"]); id != "" && id != l.id {
		return failure(req, l.id, 465, "Unknow facesluiceId")
	}
	c := l.cfg()
	switch op {
	case "Versions":
		return reply(req, l.id, fields{"name": c.Version, "buildtime": buildTime})
	case "RebootDevice":
		l.restart = true
		return reply(req, l.id, nil)
	case "GetSysTime":
		return reply(req, l.id, fields{"SysTime": l.now().Format(deviceTime)})
	case "SetSysTime":
		t, err := localTime(info["SysTime"])
		if err != nil {
			return failure(req, l.id, 465, "Value is wrong")
		}
		c.Offset = t.Unix() - time.Now().Unix()
	case "GetMQTTconfig":
		return reply(req, l.id, mqttFields(c))
	case "UpMQTTconfig":
		return l.updateMQTT(req, info, c)
	case "GetDoorconfig":
		return reply(req, l.id, doorFields(c))
	case "UpDoorconfig":
		if !updateDoor(&c, info) {
			return failure(req, l.id, 462, "Parameter error")
		}
	case "Unlock":
		return l.unlock(req, info)
	case "PushAck":
		return l.pushAck(req, info)
	case "ManualPushRecords", "ManualPushSnaps":
		return l.manual(req, info)
	case "EditPerson", "EditPersonsNew", "QueryProgress", "DelPerson", "DeletePersons", "DeleteAllPerson", "QueryPerson", "SearchPerson", "SearchPersonList":
		return l.people(req, info)
	default:
		return failure(req, l.id, 409, "Device's version can not support this interface")
	}
	if err := l.saveConfig(c); err != nil {
		return failure(req, l.id, 462, "Parameter error")
	}
	if op == "SetSysTime" {
		l.readyAt = l.now()
	}
	return reply(req, l.id, nil)
}

func (l *link) saveConfig(c store.Config) error {
	if err := l.ctx.Err(); err != nil {
		return err
	}
	if err := l.db.UpdateConfig(l.id, c); err != nil {
		return err
	}
	l.mu.Lock()
	l.config = c
	l.mu.Unlock()
	return nil
}

func flag(b bool) string {
	if b {
		return "1"
	}
	return "0"
}

var directions = []string{"entr", "exit", "unknow"}

func mqttFields(c store.Config) fields {
	out := fields{
		"StrangerUploadType": flag(!c.Stranger), "RecordUploadType": text(c.Upload),
		"KeepAliveInterval": text(c.KeepAlive), "OnlineTopic": c.OnlineTopic, "HeartbeatTopic": c.HeartbeatTopic,
		"ResumefromBreakpoint": flag(c.Resume), "BeginTime": c.BeginTime,
	}
	maps.Copy(out, c.MQTTExtra)
	return out
}

func (l *link) updateMQTT(req, info fields, c store.Config) fields {
	old := c
	c.MQTTExtra = maps.Clone(c.MQTTExtra)
	if c.MQTTExtra == nil {
		c.MQTTExtra = fields{}
	}
	var begin time.Time
	for k, v := range info {
		num := number(v, -1)
		switch k {
		case "StrangerUploadType", "ResumefromBreakpoint", "ResumefromBreakponit", "QRCode", "IDCard", "Card", "Alarm":
			if num < 0 || num > 1 {
				return failure(req, l.id, 462, "Parameter error")
			}
			switch k {
			case "StrangerUploadType":
				c.Stranger = num == 0
			case "ResumefromBreakpoint", "ResumefromBreakponit":
				c.Resume = num == 1
			default:
				c.MQTTExtra[k] = num
			}
		case "RecordUploadType":
			c.Upload = num
		case "Direction":
			if num < 0 || num >= len(directions) {
				return failure(req, l.id, 462, "Parameter error")
			}
			c.Direction = directions[num]
			c.MQTTExtra[k] = text(num)
		case "OnlineTopic":
			c.OnlineTopic = text(v)
		case "HeartbeatTopic":
			c.HeartbeatTopic = text(v)
		case "KeepAliveInterval":
			if num < 20 || num > 300 {
				return failure(req, l.id, 462, "Parameter error")
			}
			c.KeepAlive, c.Heartbeat = num, num
		case "BeginTime":
			t, err := localTime(v)
			if err != nil {
				return failure(req, l.id, 462, "Parameter error")
			}
			begin = t
			c.BeginTime = t.Format(deviceTime)
		}
	}
	if c.Resume && c.Upload == 0 && !c.Stranger {
		return failure(req, l.id, 463, "ResumefromBreakpoint need Topic Snap or Verify")
	}
	if c.Resume && !old.Resume && begin.IsZero() {
		c.BeginTime = l.now().Format(deviceTime)
	}
	if err := l.saveConfig(c); err != nil {
		return failure(req, l.id, 462, "Parameter error")
	}
	if c.Resume && !begin.IsZero() {
		for _, kind := range []string{"rec", "snap"} {
			if enabled(c, kind) {
				if err := l.db.QueueRecordsFrom(l.id, kind, begin); err != nil {
					return failure(req, l.id, 468, "queue records failed")
				}
			}
		}
	}
	// Both the will and transport keep-alive are negotiated at CONNECT.
	l.restart = c.KeepAlive != old.KeepAlive || c.OnlineTopic != old.OnlineTopic
	for kind := range l.inflight {
		if !c.Resume || !enabled(c, kind) || !begin.IsZero() {
			delete(l.inflight, kind)
		}
	}
	signal(l.wake)
	return reply(req, l.id, nil)
}

func doorFields(c store.Config) fields {
	out := fields{"OpendoorWay": text(c.DoorMode), "FaceThreshold": text(c.Threshold), "VerifyResetTime": text(c.Reset), "SnapResetTime": text(c.SnapReset), "VerifyMode": "1", "IDCardThreshold": "50"}
	maps.Copy(out, c.DoorExtra)
	return out
}

func updateDoor(c *store.Config, info fields) bool {
	c.DoorExtra = maps.Clone(c.DoorExtra)
	if c.DoorExtra == nil {
		c.DoorExtra = fields{}
	}
	for k, v := range info {
		num := number(v, -1)
		switch k {
		case "OpendoorWay":
			c.DoorMode = num
		case "FaceThreshold":
			if num < 50 || num > 100 {
				return false
			}
			c.Threshold = float64(num)
		case "VerifyResetTime":
			if num < 0 || num > 10 {
				return false
			}
			c.Reset = num
		case "SnapResetTime":
			if num < 0 || num > 15 {
				return false
			}
			c.SnapReset = num
		case "VerifyMode", "IDCardThreshold", "IsMaskOK", "IsCardOK", "Wiegand", "PublicMjCardNo", "AutoMjCardBgnNo", "AutoMjCardEndNo", "ControlType", "IOType", "IOStayTime", "DoorContactTime", "Endian", "CardMode", "IsOutFF", "KeepCardZero", "PasswordEnable", "PasswordType":
			if num < 0 || k == "VerifyMode" && !slices.Contains([]int{1, 2, 3, 4, 5, 21, 22, 23, 24, 25, 26}, num&0xff) {
				return false
			}
			c.DoorExtra[k] = text(v)
		}
	}
	return c.Validate() == nil
}
