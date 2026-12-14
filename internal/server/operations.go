package server

import (
	"fmt"
	"slices"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/ravenmk2/frt-simulator/internal/scheduler"
	"github.com/ravenmk2/frt-simulator/internal/store"
)

func (a *app) people(c *gin.Context) {
	offset, size := page(c)
	list, total, e := a.db.SearchPersons(c.Query("deviceId"), c.Query("q"), "", "", offset, size)
	if e != nil {
		fail(c, e)
		return
	}
	c.JSON(200, gin.H{"items": list, "total": total})
}
func (a *app) savePeople(c *gin.Context) {
	var req struct {
		IDs, CustomIDs        []string
		DeviceID, Prefix, Pic string
		Count                 int
		People                []store.Person
		All                   bool
	}
	if !bind(c, &req) {
		return
	}
	c.Set("target", req.DeviceID+" "+target(req.IDs)+" "+target(req.CustomIDs))
	if c.FullPath() == "/api/people/delete" {
		if req.All {
			e := a.db.DeleteAllPersons(req.DeviceID)
			finish(c, e)
		} else {
			finish(c, a.db.DeletePersons(req.DeviceID, req.CustomIDs))
		}
		return
	}
	if len(req.IDs) == 0 {
		fail(c, store.ErrInvalid)
		return
	}
	var err error
	list := []store.Person{}
	switch c.FullPath() {
	case "/api/people/generate":
		if req.Count < 1 || req.Count > 100000 || len(req.Prefix) > 42 || strings.ContainsAny(req.Prefix, ",\r\n") {
			fail(c, store.ErrInvalid)
			return
		}
		hash := ""
		if req.Pic != "" {
			hash, err = a.db.PutPhoto(req.Pic)
			if err != nil {
				fail(c, err)
				return
			}
		}
		for i := 1; i <= req.Count; i++ {
			key := fmt.Sprintf("%s%06d", req.Prefix, i)
			list = append(list, store.Person{CustomID: key, Name: "测试人员 " + key, Blob: hash, Source: "generated"})
		}
	case "/api/people/copy":
		if req.All {
			list, _, err = a.db.SearchPersons(req.DeviceID, "", "", "", 0, -1)
			if err != nil {
				fail(c, err)
				return
			}
		} else {
			for _, id := range req.CustomIDs {
				p, e := a.db.GetPerson(req.DeviceID, id)
				if e != nil {
					fail(c, e)
					return
				}
				list = append(list, p)
			}
		}
		for i := range list {
			list[i].Source = "copy"
		}
	default:
		for _, p := range req.People {
			p.Source = "web"
			p.Blob = ""
			prepared, e := a.db.PreparePerson(p)
			if e != nil {
				fail(c, e)
				return
			}
			list = append(list, prepared)
		}
	}
	if len(list) == 0 {
		fail(c, store.ErrInvalid)
		return
	}
	for _, id := range req.IDs {
		if c.Request.Context().Err() != nil {
			return
		}
		if e := a.db.PutPeople(id, slices.Clone(list)); e != nil {
			fail(c, fmt.Errorf("设备 %s 操作失败，之前已完成的设备保留变更。%w", id, e))
			return
		}
	}
	c.JSON(200, gin.H{"count": len(req.IDs) * len(list)})
}
func (a *app) recognize(c *gin.Context) {
	var req struct {
		store.Recognition
		DeviceID string
	}
	if !bind(c, &req) {
		return
	}
	c.Set("target", req.DeviceID+" "+req.CustomID)
	if c.FullPath() == "/api/recognize/preview" {
		packet, e := a.manager.Preview(req.DeviceID, req.Recognition)
		if e != nil {
			fail(c, e)
			return
		}
		c.JSON(200, packet)
		return
	}
	r, e := a.manager.Recognize(req.DeviceID, req.Recognition)
	if e != nil {
		fail(c, e)
		return
	}
	c.JSON(200, r)
}
func (a *app) records(c *gin.Context) {
	offset, size := page(c)
	list, total, e := a.db.Records(c.Query("deviceId"), c.Query("q"), offset, size)
	if e != nil {
		fail(c, e)
		return
	}
	c.JSON(200, gin.H{"items": list, "total": total})
}
func (a *app) tasks(c *gin.Context) {
	a.control.Lock()
	defer a.control.Unlock()
	if c.Request.Method == "GET" {
		list, e := a.jobs.List()
		if e != nil {
			fail(c, e)
			return
		}
		c.JSON(200, list)
		return
	}
	if strings.HasSuffix(c.FullPath(), "action") {
		var req struct {
			IDs    []int64
			Action string
		}
		if !bind(c, &req) {
			return
		}
		c.Set("target", req.Action+" "+fmt.Sprint(req.IDs))
		finish(c, a.jobs.Action(req.IDs, req.Action))
		return
	}
	var req struct {
		IDs  []string
		Task scheduler.Task
	}
	if !bind(c, &req) {
		return
	}
	c.Set("target", req.Task.Name+" "+target(req.IDs))
	finish(c, a.jobs.Create(req.IDs, req.Task))
}
func (a *app) storage(c *gin.Context) {
	s, e := a.db.Storage(strings.TrimPrefix(c.FullPath(), "/api/storage/"))
	if e != nil {
		fail(c, e)
		return
	}
	c.JSON(200, s)
}

func (a *app) replay(c *gin.Context) {
	var req struct {
		DeviceID string
		ID       int64
	}
	if !bind(c, &req) {
		return
	}
	c.Set("target", fmt.Sprintf("%s #%d", req.DeviceID, req.ID))
	finish(c, a.manager.Replay(req.DeviceID, req.ID))
}
