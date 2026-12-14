package store

import (
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

func Defaults() Config {
	return Config{Broker: "tcp://127.0.0.1:1883", IP: "127.0.0.1", Model: "FRT", Version: "V2.0.3", Topic: "mqtt/face/{ID}", OnlineTopic: "mqtt/face/basic", HeartbeatTopic: "mqtt/face/heartbeat", KeepAlive: 60, Heartbeat: 60, Clean: true, Reconnect: 5, OnlineRetry: 10, Upload: 1, Stranger: true, Direction: "entr", AckTimeout: 10, Threshold: 80, RebootMs: 3000, SimilarityMin: 85, SimilarityMax: 99}
}

var DeviceID = regexp.MustCompile("^[a-zA-Z0-9_-]{1,64}$")

func (c Config) Validate() error {
	if c.DoorMode == 3 && (!c.Resume || c.Upload == 0) {
		return errors.New("平台核验模式需要开启断点续传和记录上传")
	}
	if c.BeginTime != "" {
		if _, err := c.ReplayStart(); err != nil {
			return errors.New("补报起始时间请使用 YYYY-MM-DD HH:mm:ss")
		}
	}
	u, e := url.Parse(c.Broker)
	if e != nil || (u.Scheme != "tcp" && u.Scheme != "ssl" && u.Scheme != "tls") || u.User != nil || u.Hostname() == "" || u.Port() == "" || u.RawQuery != "" || u.Path != "" || u.Fragment != "" {
		return errors.New("连接地址应为 tcp://主机:端口 或 ssl://主机:端口")
	}
	for _, topic := range []string{c.Topic, c.OnlineTopic, c.HeartbeatTopic} {
		if strings.TrimSpace(topic) == "" || strings.ContainsAny(topic, "#+\x00") {
			return errors.New("主题为空或含通配符")
		}
	}
	if c.Direction != "entr" && c.Direction != "exit" && c.Direction != "unknow" {
		return errors.New("方向无效")
	}
	for _, n := range []int{c.KeepAlive, c.Heartbeat, c.Reconnect, c.OnlineRetry, c.AckTimeout} {
		if n < 1 || n > 65535 {
			return errors.New("心跳或超时应为 1 至 65535 秒")
		}
	}
	if c.QoS > 2 || c.Upload < 0 || c.Upload > 2 || c.Threshold < 0 || c.Threshold > 100 || c.Reset < 0 || c.SnapReset < 0 || c.DoorMode < 0 || c.DoorMode > 3 || c.DelayMs < 0 || c.DelayMs > 600000 || c.RebootMs < 0 || c.RebootMs > 600000 || c.SimilarityMin < 0 || c.SimilarityMax > 100 || c.SimilarityMax < c.SimilarityMin {
		return ErrInvalid
	}
	return nil
}

func (c Config) ReplayStart() (time.Time, error) {
	return time.ParseInLocation(time.DateTime, strings.Replace(c.BeginTime, "T", " ", 1), time.Local)
}

var reservedName = regexp.MustCompile("(?i)^(CON|PRN|AUX|NUL|COM[0-9]|LPT[0-9])$")

func folder(id string, used map[string]bool) string {
	if reservedName.MatchString(id) || used[strings.ToLower(id)] {
		return "~" + hex.EncodeToString([]byte(id))
	}
	return id
}
func validFolder(name string) bool {
	if strings.HasPrefix(name, "~") {
		b, err := hex.DecodeString(name[1:])
		return err == nil && DeviceID.Match(b) && name == "~"+hex.EncodeToString(b)
	}
	return DeviceID.MatchString(name) && !reservedName.MatchString(name)
}

func (s *Store) discover() error {
	dirs, err := os.ReadDir(filepath.Join(s.Root, "devices"))
	if err != nil {
		return err
	}
	used := map[string]bool{}
	var maxTask, maxRecord int64
	for _, dir := range dirs {
		name := dir.Name()
		if !dir.IsDir() || !validFolder(name) || used[strings.ToLower(name)] {
			return fmt.Errorf("invalid device directory: %s", name)
		}
		used[strings.ToLower(name)] = true
		e, err := s.loadEntry(name)
		if err != nil {
			return fmt.Errorf("load device %s: %w", name, err)
		}
		if s.devices[e.device.ID] != nil {
			return fmt.Errorf("duplicate device ID %s", e.device.ID)
		}
		s.devices[e.device.ID] = e
		if len(e.recent) > 0 {
			maxRecord = max(maxRecord, e.recent[len(e.recent)-1].id)
		}
		for id := range e.tasks {
			maxTask = max(maxTask, id)
		}
	}
	for name, id := range map[string]int64{"record": maxRecord, "task": maxTask} {
		if _, err = s.Exec("UPDATE sequence SET high_water=? WHERE name=? AND high_water<?", id, name, id); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) loadEntry(name string) (*entry, error) {
	e := &entry{path: filepath.Join(s.Root, "devices", name, "device.db")}
	if err := s.pin(e); err != nil {
		return nil, err
	}
	defer s.unpin(e)
	d := &e.device
	var data string
	if err := e.db.QueryRow("SELECT id,name,coalesce(group_id,''),coalesce(template_id,''),config,enabled,persons FROM device").Scan(&d.ID, &d.Name, &d.GroupID, &d.TemplateID, &data, &d.Enabled, &d.Persons); err != nil {
		return nil, err
	}
	if !DeviceID.MatchString(d.ID) || (name != d.ID && name != "~"+hex.EncodeToString([]byte(d.ID))) {
		return nil, errors.New("device ID does not match directory")
	}
	if err := json.Unmarshal([]byte(data), &d.Config); err != nil {
		return nil, err
	}
	if err := e.loadRecords(); err != nil {
		return nil, err
	}
	if err := e.loadTasks(); err != nil {
		return nil, err
	}
	return e, nil
}

func cloneDevice(d Device) Device {
	// MQTT/Door configuration may contain nested maps that callers update.
	if d.Config.MQTTExtra != nil || d.Config.DoorExtra != nil {
		var cfg Config
		if err := json.Unmarshal([]byte(JSON(d.Config)), &cfg); err != nil {
			panic(err)
		}
		d.Config = cfg
	}
	return d
}

func (s *Store) Device(id string) (Device, error) {
	s.gate.RLock()
	defer s.gate.RUnlock()
	e := s.devices[id]
	if e == nil || s.closed {
		return Device{}, sql.ErrNoRows
	}
	e.meta.RLock()
	defer e.meta.RUnlock()
	return cloneDevice(e.device), nil
}
func (s *Store) Devices() ([]Device, error) {
	s.gate.RLock()
	defer s.gate.RUnlock()
	if s.closed {
		return nil, errors.New("store closed")
	}
	out := make([]Device, 0, len(s.devices))
	for _, e := range s.devices {
		e.meta.RLock()
		out = append(out, cloneDevice(e.device))
		e.meta.RUnlock()
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

func (s *Store) UpdateConfig(id string, c Config) error {
	if err := c.Validate(); err != nil {
		return err
	}
	d, release, err := s.acquire(id)
	if err != nil {
		return err
	}
	defer release()
	if _, err = d.db.Exec("UPDATE device SET config=?", JSON(c)); err == nil {
		d.meta.Lock()
		defer d.meta.Unlock()
		d.device.Config = c
		d.device = cloneDevice(d.device)
	}
	return err
}

func (s *Store) validateDevice(d Device) error {
	if !DeviceID.MatchString(d.ID) {
		return errors.New("设备 ID 仅支持 1 到 64 位字母、数字、下划线和短横线")
	}
	if err := d.Config.Validate(); err != nil {
		return err
	}
	for table, id := range map[string]string{"device_group": d.GroupID, "template": d.TemplateID} {
		if id != "" {
			var found int
			if err := s.QueryRow("SELECT 1 FROM "+table+" WHERE id=?", id).Scan(&found); err != nil {
				return err
			}
		}
	}
	return nil
}

// ChangeDevices validates the full proposed fleet before touching any files.
// The callback works on detached copies while terminal config writes are paused.
func (s *Store) ChangeDevices(create bool, edit func(map[string]Device) ([]Device, error)) error {
	s.gate.Lock()
	defer s.gate.Unlock()
	if s.closed {
		return errors.New("store closed")
	}
	all := make(map[string]Device, len(s.devices))
	used := map[string]bool{}
	for id, e := range s.devices {
		all[id] = cloneDevice(e.device)
		used[strings.ToLower(e.folder())] = true
	}
	changes, err := edit(all)
	if err != nil {
		return err
	}
	var plan []change
	seen := map[string]bool{}
	for _, d := range changes {
		e := s.devices[d.ID]
		if seen[d.ID] || create && e != nil {
			return errors.New("设备编号已存在或重复")
		}
		if !create && e == nil {
			return sql.ErrNoRows
		}
		seen[d.ID] = true
		if err = s.validateDevice(d); err != nil {
			return err
		}
		if d.Name == "" {
			d.Name = d.ID
		}
		if create {
			name := folder(d.ID, used)
			used[strings.ToLower(name)] = true
			if _, err = os.Lstat(filepath.Join(s.Root, "devices", name)); !os.IsNotExist(err) {
				return errors.New("设备目录已存在")
			}
			plan = append(plan, change{Dir: name, Device: &d, Create: true})
		} else {
			plan = append(plan, change{Dir: e.folder(), Device: &d})
		}
	}
	return s.apply(plan)
}
func (e *entry) folder() string { return filepath.Base(filepath.Dir(e.path)) }
func (s *Store) CreateDevice(d Device) error {
	return s.ChangeDevices(true, func(map[string]Device) ([]Device, error) { return []Device{d}, nil })
}

func (s *Store) DeleteLibrary(template bool, id string) error {
	s.gate.Lock()
	defer s.gate.Unlock()
	if id == "" {
		return ErrInvalid
	}
	var plan []change
	for _, e := range s.devices {
		d := e.device
		switch {
		case template && d.TemplateID == id:
			d.TemplateID = ""
		case !template && d.GroupID == id:
			d.GroupID = ""
		default:
			continue
		}
		plan = append(plan, change{Dir: e.folder(), Device: &d})
	}
	table := "device_group"
	if template {
		table = "template"
	}
	var name, config string
	column := "''"
	if template {
		column = "config"
	}
	if err := s.QueryRow("SELECT name,"+column+" FROM "+table+" WHERE id=?", id).Scan(&name, &config); err != nil {
		return err
	}
	return s.apply(append(plan, change{Library: &libraryChange{Template: template, ID: id, Name: name, Config: config, Delete: true}}))
}
