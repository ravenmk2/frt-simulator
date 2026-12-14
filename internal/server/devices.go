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
		q := "SELECT id,name,'' FROM device_group ORDER BY name"
		if templates {
			q = "SELECT id,name,config FROM template ORDER BY name"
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
		e := a.db.DeleteLibrary(templates, i.ID)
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
			_, err = a.db.Exec("INSERT INTO template(name,config,id) VALUES(?,?,?)", i.Name, store.JSON(cfg), i.ID)
		} else {
			_, err = a.db.Exec("UPDATE template SET name=?,config=? WHERE id=?", i.Name, store.JSON(cfg), i.ID)
		}
	} else if create {
		_, err = a.db.Exec("INSERT INTO device_group(name,id) VALUES(?,?)", i.Name, i.ID)
	} else {
		_, err = a.db.Exec("UPDATE device_group SET name=? WHERE id=?", i.Name, i.ID)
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
	if e := db.QueryRow("SELECT config FROM template WHERE id=?", id).Scan(&raw); e != nil {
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
func checkTopics(all map[string]store.Device) error {
	seen := map[[2]string]string{}
	for id, d := range all {
		if !d.Enabled {
			continue
		}
		broker, topic := d.Config.Broker, d.Config.Topic
		broker = strings.Replace(strings.ToLower(broker), "tls://", "ssl://", 1)
		key := [2]string{broker, strings.ReplaceAll(topic, "{ID}", id)}
		if first, ok := seen[key]; ok {
			return fmt.Errorf("设备 %s 和 %s 的下行主题重复，请在主题中使用 {ID}", first, id)
		}
		seen[key] = id
	}
	return nil
}
func lookup(all map[string]store.Device, id string) (store.Device, error) {
	d, ok := all[id]
	if !ok {
		return d, sql.ErrNoRows
	}
	return d, nil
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
	e := a.db.ChangeDevices(!req.Update, func(all map[string]store.Device) ([]store.Device, error) {
		for _, v := range req.Devices {
			ids = append(ids, v.ID)
			if a.reserved[v.ID] {
				return nil, errors.New("设备编号已保留给真实终端")
			}
			d := store.Device{ID: v.ID, Config: store.Defaults()}
			if !req.Update && v.CopyFrom != "" {
				source, e := lookup(all, v.CopyFrom)
				if e != nil {
					return nil, e
				}
				d.Config, d.TemplateID = source.Config, source.TemplateID
			}
			if req.Update {
				var e error
				d, e = lookup(all, v.ID)
				if e != nil {
					return nil, e
				}
			}
			if v.TemplateID != "" && v.TemplateID != d.TemplateID {
				if e := templateConfig(a.db, v.TemplateID, &d.Config); e != nil {
					return nil, e
				}
			}
			d.Name = v.Name
			d.GroupID = v.GroupID
			d.TemplateID = v.TemplateID
			if v.Enabled != nil {
				d.Enabled = *v.Enabled
			}
			if e := mergeConfig(&d.Config, v.Config); e != nil {
				return nil, e
			}
			all[d.ID] = d
			changed = append(changed, d)
		}
		return changed, checkTopics(all)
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
	if req.Action == "delete" {
		finish(c, a.deleteDevices(req.IDs))
		return
	}
	e := a.db.ChangeDevices(false, func(all map[string]store.Device) ([]store.Device, error) {
		for _, id := range req.IDs {
			if req.Action == "start" && a.reserved[id] {
				return nil, errors.New("设备编号已保留给真实终端")
			}
			d, e := lookup(all, id)
			if e != nil {
				return nil, e
			}
			switch req.Action {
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
					if req.TemplateID != "" {
						d.TemplateID = req.TemplateID
						if e = templateConfig(a.db, d.TemplateID, &d.Config); e != nil {
							return nil, e
						}
					}
					if e = mergeConfig(&d.Config, req.Config); e != nil {
						return nil, e
					}
				}
				all[d.ID] = d
			default:
				return nil, errors.New("未知设备操作")
			}
			changed = append(changed, d)
		}
		if req.Action == "configure" || req.Action == "start" {
			return changed, checkTopics(all)
		}
		return changed, nil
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
		case "stop":
			wg.Go(func() {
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

func (a *app) deleteDevices(ids []string) error {
	selected := map[string]store.Device{}
	for _, id := range ids {
		d, err := a.db.Device(id)
		if err != nil {
			return err
		}
		if _, ok := selected[id]; ok {
			return store.ErrInvalid
		}
		selected[id] = d
	}
	var wg sync.WaitGroup
	for id := range selected {
		wg.Go(func() { a.jobs.RemoveDevice(id); a.manager.Remove(id) })
	}
	wg.Wait()
	if err := a.db.DeleteDevices(ids); err != nil {
		for _, d := range selected {
			a.manager.Sync(d)
		}
		return errors.Join(err, a.jobs.ResumeDevices(selected))
	}
	return nil
}
