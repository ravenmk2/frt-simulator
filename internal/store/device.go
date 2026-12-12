package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"net/url"
	"regexp"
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

const deviceFields = "SELECT id,name,coalesce(group_id,''),coalesce(template_id,''),config,enabled,persons FROM devices"

func readDevice(row scanner) (Device, error) {
	var d Device
	var data string
	if err := row.Scan(&d.ID, &d.Name, &d.GroupID, &d.TemplateID, &data, &d.Enabled, &d.Persons); err != nil {
		return d, err
	}
	return d, json.Unmarshal([]byte(data), &d.Config)
}
func (s *Store) Device(id string) (Device, error) {
	return readDevice(s.QueryRow(deviceFields+" WHERE id=?", id))
}
func (s *Store) Devices() ([]Device, error) {
	rows, err := s.Query(deviceFields + " ORDER BY id")
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []Device{}
	for rows.Next() {
		d, err := readDevice(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}
func (s *Store) UpdateConfig(id string, c Config) error {
	if err := c.Validate(); err != nil {
		return err
	}
	_, err := s.Exec("UPDATE devices SET config=? WHERE id=?", JSON(c), id)
	return err
}
func PutDevice(tx *sql.Tx, d Device, update bool) error {
	if !DeviceID.MatchString(d.ID) {
		return errors.New("设备 ID 仅支持 1 到 64 位字母、数字、下划线和短横线")
	}
	if err := d.Config.Validate(); err != nil {
		return err
	}
	if d.Name == "" {
		d.Name = d.ID
	}
	if update {
		r, err := tx.Exec("UPDATE devices SET name=?,group_id=nullif(?,''),template_id=nullif(?,''),config=?,enabled=? WHERE id=?", d.Name, d.GroupID, d.TemplateID, JSON(d.Config), d.Enabled, d.ID)
		if err != nil {
			return err
		}
		if n, _ := r.RowsAffected(); n == 0 {
			return sql.ErrNoRows
		}
		return nil
	}
	_, err := tx.Exec("INSERT INTO devices(id,name,group_id,template_id,config,enabled) VALUES(?,?,nullif(?,''),nullif(?,''),?,?)", d.ID, d.Name, d.GroupID, d.TemplateID, JSON(d.Config), d.Enabled)
	return err
}
func DeviceIn(tx *sql.Tx, id string) (Device, error) {
	return readDevice(tx.QueryRow(deviceFields+" WHERE id=?", id))
}
