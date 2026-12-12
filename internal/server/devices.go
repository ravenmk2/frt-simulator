package server

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"

	"github.com/gin-gonic/gin"
	"github.com/ravenmk2/frt-simulator/internal/store"
)

func sanitize(cfg *store.Config) {
	cfg.Password = ""
	cfg.MQTTExtra = nil
	cfg.DoorExtra = nil
}
func (a *app) devices(c *gin.Context) {
	ds, e := a.db.Devices()
	if e != nil {
		fail(c, e)
		return
	}
	for i, d := range ds {
		sanitize(&ds[i].Config)
		status := a.manager.Status(d.ID)
		ds[i].State = status.State
		ds[i].Error = status.Error
	}
	c.JSON(200, ds)
}

type library struct {
	ID     string        `json:"id"`
	Name   string        `json:"name"`
	Config *store.Config `json:"config,omitempty"`
}

func (a *app) library(c *gin.Context) {
	templates := strings.HasPrefix(c.FullPath(), "/api/templates")
	if c.Request.Method == "GET" {
		q := "SELECT id,name,'' FROM groups ORDER BY name"
		if templates {
			q = "SELECT id,name,config FROM templates ORDER BY name"
		}
		rows, e := a.db.Query(q)
		if e != nil {
			fail(c, e)
			return
		}
		defer func() { _ = rows.Close() }()
		out := []library{}
		for rows.Next() {
			var item library
			var raw string
			if e = rows.Scan(&item.ID, &item.Name, &raw); e != nil {
				fail(c, e)
				return
			}
			if templates {
				cfg := store.Defaults()
				if e = json.Unmarshal([]byte(raw), &cfg); e != nil {
					fail(c, e)
					return
				}
				sanitize(&cfg)
				item.Config = &cfg
			}
			out = append(out, item)
		}
		c.JSON(200, out)
		return
	}
	var i struct {
		ID, Name string
		Config   json.RawMessage
	}
	if !bind(c, &i) {
		return
	}
	c.Set("target", i.Name+" "+i.ID)
	a.control.Lock()
	defer a.control.Unlock()
	if strings.HasSuffix(c.FullPath(), "/delete") {
		q := "DELETE FROM groups WHERE id=?"
		if templates {
			q = "DELETE FROM templates WHERE id=?"
		}
		_, e := a.db.Exec(q, i.ID)
		finish(c, e)
		return
	}
	if strings.TrimSpace(i.Name) == "" {
		fail(c, store.ErrInvalid)
		return
	}
	create := i.ID == ""
	if create {
		i.ID = randomToken()[:16]
	}
	var err error
	if templates {
		cfg := store.Defaults()
		if !create {
			if err = templateConfig(a.db, i.ID, &cfg); err != nil {
				fail(c, err)
				return
			}
		}
		if err = mergeConfig(&cfg, i.Config); err != nil {
			fail(c, err)
			return
		}
		if create {
			_, err = a.db.Exec("INSERT INTO templates(name,config,id) VALUES(?,?,?)", i.Name, store.JSON(cfg), i.ID)
		} else {
			_, err = a.db.Exec("UPDATE templates SET name=?,config=? WHERE id=?", i.Name, store.JSON(cfg), i.ID)
		}
	} else if create {
		_, err = a.db.Exec("INSERT INTO groups(name,id) VALUES(?,?)", i.Name, i.ID)
	} else {
		_, err = a.db.Exec("UPDATE groups SET name=? WHERE id=?", i.Name, i.ID)
	}
	if err != nil {
		fail(c, err)
		return
	}
	c.JSON(200, gin.H{"id": i.ID})
}

type querier interface{ QueryRow(string, ...any) *sql.Row }

func templateConfig(db querier, id string, cfg *store.Config) error {
	var raw string
	if e := db.QueryRow("SELECT config FROM templates WHERE id=?", id).Scan(&raw); e != nil {
		return e
	}
	*cfg = store.Defaults()
	return json.Unmarshal([]byte(raw), cfg)
}
func mergeConfig(cfg *store.Config, raw json.RawMessage) error {
	old, previousBroker := cfg.Password, cfg.Broker
	cfg.Password = ""
	if len(raw) > 0 {
		if e := json.Unmarshal(raw, cfg); e != nil {
			return e
		}
	}
	if cfg.Password == "" && cfg.Broker == previousBroker {
		cfg.Password = old
	}
	return cfg.Validate()
}

// Two devices listening on the same concrete topic can inadvertently process
// one another's commands, including a bulk delete without a facesluiceId.
func checkTopics(tx *sql.Tx) error {
	rows, err := tx.Query(`SELECT id,json_extract(config,'$.broker'),json_extract(config,'$.topic') FROM devices WHERE enabled=1`)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	seen := map[[2]string]string{}
	for rows.Next() {
		var id, broker, topic string
		if err = rows.Scan(&id, &broker, &topic); err != nil {
			return err
		}
		broker = strings.Replace(strings.ToLower(broker), "tls://", "ssl://", 1)
		key := [2]string{broker, strings.ReplaceAll(topic, "{ID}", id)}
		if first, ok := seen[key]; ok {
			return fmt.Errorf("设备 %s 和 %s 的下行主题重复，请在主题中使用 {ID}", first, id)
		}
		seen[key] = id
	}
	return rows.Err()
}

func applyReplayStart(tx *sql.Tx, d store.Device, old store.Config) error {
	cfg := d.Config
	if !cfg.Resume || cfg.BeginTime == "" || (cfg.BeginTime == old.BeginTime && old.Resume) {
		return nil
	}
	t, err := cfg.ReplayStart()
	if err != nil {
		return err
	}
	_, err = tx.Exec(`UPDATE records SET state='pending'
		WHERE device=? AND stamp>=? AND ((kind='rec' AND ?) OR (kind='snap' AND ?))`, d.ID, t.UnixMilli(), cfg.Upload != 0, cfg.Stranger)
	return err
}

func (a *app) saveDevices(c *gin.Context) {
	var req struct {
		Devices []struct {
			ID, Name, GroupID, TemplateID, CopyFrom string
			Config                                  json.RawMessage
			Enabled                                 *bool
		}
		Update bool
	}
	if !bind(c, &req) {
		return
	}
	if len(req.Devices) == 0 {
		fail(c, store.ErrInvalid)
		return
	}
	a.control.Lock()
	defer a.control.Unlock()
	var changed []store.Device
	var ids []string
	e := a.db.Write(func(tx *sql.Tx) error {
		for _, v := range req.Devices {
			ids = append(ids, v.ID)
			if a.reserved[v.ID] {
				return errors.New("设备编号已保留给真实终端")
			}
			d := store.Device{ID: v.ID, Config: store.Defaults()}
			if !req.Update && v.CopyFrom != "" {
				source, e := store.DeviceIn(tx, v.CopyFrom)
				if e != nil {
					return e
				}
				d.Config, d.TemplateID = source.Config, source.TemplateID
			}
			if req.Update {
				var e error
				d, e = store.DeviceIn(tx, v.ID)
				if e != nil {
					return e
				}
			}
			old := d.Config
			if v.TemplateID != "" && v.TemplateID != d.TemplateID {
				if e := templateConfig(tx, v.TemplateID, &d.Config); e != nil {
					return e
				}
			}
			d.Name = v.Name
			d.GroupID = v.GroupID
			d.TemplateID = v.TemplateID
			if v.Enabled != nil {
				d.Enabled = *v.Enabled
			}
			if e := mergeConfig(&d.Config, v.Config); e != nil {
				return e
			}
			if e := store.PutDevice(tx, d, req.Update); e != nil {
				return e
			}
			if req.Update {
				if e := applyReplayStart(tx, d, old); e != nil {
					return e
				}
			}
			changed = append(changed, d)
		}
		return checkTopics(tx)
	})
	c.Set("target", target(ids))
	if e == nil {
		for _, d := range changed {
			a.manager.Sync(d)
		}
	}
	finish(c, e)
}
func (a *app) deviceAction(c *gin.Context) {
	var req struct {
		IDs                         []string
		Action, GroupID, TemplateID string
		Config                      json.RawMessage
		Rate                        int
	}
	if !bind(c, &req) {
		return
	}
	if len(req.IDs) == 0 {
		fail(c, store.ErrInvalid)
		return
	}
	c.Set("target", req.Action+" "+target(req.IDs))
	a.control.Lock()
	defer a.control.Unlock()
	var changed []store.Device
	e := a.db.Write(func(tx *sql.Tx) error {
		for _, id := range req.IDs {
			if req.Action == "start" && a.reserved[id] {
				return errors.New("设备编号已保留给真实终端")
			}
			d, e := store.DeviceIn(tx, id)
			if e != nil {
				return e
			}
			switch req.Action {
			case "delete":
				if _, e = tx.Exec("DELETE FROM devices WHERE id=?", id); e != nil {
					return e
				}
			case "reboot":
			case "move", "start", "stop", "configure":
				switch req.Action {
				case "move":
					d.GroupID = req.GroupID
				case "start":
					d.Enabled = true
				case "stop":
					d.Enabled = false
				case "configure":
					old := d.Config
					if req.TemplateID != "" {
						d.TemplateID = req.TemplateID
						if e = templateConfig(tx, d.TemplateID, &d.Config); e != nil {
							return e
						}
					}
					if e = mergeConfig(&d.Config, req.Config); e != nil {
						return e
					}
					if e = applyReplayStart(tx, d, old); e != nil {
						return e
					}
				}
				if e = store.PutDevice(tx, d, true); e != nil {
					return e
				}
			default:
				return errors.New("未知设备操作")
			}
			changed = append(changed, d)
		}
		if req.Action == "configure" || req.Action == "start" {
			return checkTopics(tx)
		}
		return nil
	})
	if e != nil {
		fail(c, e)
		return
	}
	if req.Rate > 0 {
		a.manager.SetRate(req.Rate)
	}
	var wg sync.WaitGroup
	for _, d := range changed {
		switch req.Action {
		case "move":
		case "reboot":
			a.manager.Reboot(d.ID)
		case "delete", "stop":
			wg.Go(func() {
				if req.Action == "delete" {
					a.jobs.RemoveDevice(d.ID)
				}
				a.manager.Remove(d.ID)
			})
		case "start":
			if a.manager.Status(d.ID).State == "stopped" {
				a.manager.Sync(d)
			}
		default:
			a.manager.Sync(d)
		}
	}
	wg.Wait()
	ok(c)
}
