// Package server exposes the embedded console and authenticated simulator API.
package server

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
	"sync"

	"github.com/gin-gonic/gin"
	"github.com/ravenmk2/frt-simulator/internal/scheduler"
	"github.com/ravenmk2/frt-simulator/internal/store"
	"github.com/ravenmk2/frt-simulator/internal/terminal"
	"github.com/ravenmk2/frt-simulator/web"
)

type app struct {
	reserved map[string]bool
	db       *store.Store
	manager  *terminal.Manager
	jobs     *scheduler.Scheduler
	control  sync.RWMutex
	throttle throttle
	metrics  monitor
	ctx      context.Context
}

func New(ctx context.Context, db *store.Store) (http.Handler, func(), error) {
	reserved := map[string]bool{}
	for id := range strings.SplitSeq(os.Getenv("FRT_RESERVED_IDS"), ",") {
		if id = strings.TrimSpace(id); id != "" {
			reserved[id] = true
		}
	}
	manager := terminal.New(db, 50)
	ds, e := db.Devices()
	if e != nil {
		manager.Close()
		return nil, nil, e
	}
	for _, d := range ds {
		if d.Enabled && reserved[d.ID] {
			if err := db.ChangeDevices(false, func(all map[string]store.Device) ([]store.Device, error) {
				d.Enabled = false
				return []store.Device{d}, nil
			}); err != nil {
				manager.Close()
				return nil, nil, err
			}
			continue
		}
		if d.Enabled {
			manager.Sync(d)
		}
	}
	jobs, e := scheduler.New(db, manager)
	if e != nil {
		manager.Close()
		return nil, nil, e
	}
	ctx, cancel := context.WithCancel(ctx)
	a := &app{db: db, manager: manager, jobs: jobs, ctx: ctx, reserved: reserved}
	done := make(chan struct{})
	go func() { defer close(done); a.collect() }()
	return a.routes(), func() { cancel(); <-done; jobs.Close(); manager.Close() }, nil
}
func (a *app) routes() http.Handler {
	r := gin.New()
	r.Use(gin.Recovery())
	_ = r.SetTrustedProxies(nil)
	r.GET("/healthz", func(c *gin.Context) {
		if err := a.db.PingContext(c.Request.Context()); err != nil {
			c.String(503, "db unavailable")
			return
		}
		c.String(200, "ok")
	})
	api := r.Group("/api", func(c *gin.Context) {
		c.Header("Cache-Control", "no-store")
		if c.Request.Method == "POST" {
			if c.ContentType() != "application/json" && c.Request.ContentLength != 0 {
				c.AbortWithStatusJSON(415, gin.H{"error": "需要 application/json"})
				return
			}
			c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 64<<20)
		}
		c.Next()
	})
	api.GET("/me", a.me)
	api.POST("/setup", a.login)
	api.POST("/login", a.login)
	api.Use(a.require)
	api.Use(a.deviceAccess)
	api.POST("/logout", a.logout)
	api.GET("/users", admin, a.users)
	api.POST("/users", admin, a.saveUser)
	api.GET("/audit", admin, a.audits)
	api.GET("/defaults", func(c *gin.Context) { c.JSON(200, store.Defaults()) })
	api.GET("/devices", a.devices)
	api.POST("/devices", a.saveDevices)
	api.POST("/devices/action", a.deviceAction)
	for _, path := range []string{"/groups", "/templates"} {
		api.GET(path, a.library)
		api.POST(path, a.library)
		api.POST(path+"/delete", a.library)
	}
	api.GET("/people", a.people)
	for _, path := range []string{"/people", "/people/generate", "/people/delete", "/people/copy"} {
		api.POST(path, a.savePeople)
	}
	api.POST("/recognize", a.recognize)
	api.POST("/recognize/preview", a.recognize)
	api.POST("/records/replay", a.replay)
	api.GET("/records", a.records)
	api.GET("/tasks", a.tasks)
	api.POST("/tasks", a.tasks)
	api.POST("/tasks/action", a.tasks)
	api.GET("/storage", a.storage)
	api.POST("/storage/check", admin, a.storage)
	api.POST("/storage/gc", admin, a.storage)
	api.GET("/blobs/:hash", func(c *gin.Context) {
		path, e := a.db.BlobPath(c.Param("hash"))
		if e != nil {
			c.Status(404)
			return
		}
		c.Header("X-Content-Type-Options", "nosniff")
		c.File(path)
	})
	api.GET("/stats", a.stats)
	api.GET("/ws", a.ws)
	spa := SPAHandler(web.DistFS())
	r.NoRoute(func(c *gin.Context) {
		if strings.HasPrefix(c.Request.URL.Path, "/api/") || c.Request.Method != "GET" {
			c.AbortWithStatus(404)
			return
		}
		spa.ServeHTTP(c.Writer, c.Request)
	})
	return http.NewCrossOriginProtection().Handler(r)
}
func target(ids []string) string {
	if len(ids) > 10 {
		return fmt.Sprintf("%s…（共 %d 个）", strings.Join(ids[:10], ","), len(ids))
	}
	return strings.Join(ids, ",")
}
func fail(c *gin.Context, e error) {
	msg := e.Error()
	switch {
	case errors.Is(e, sql.ErrNoRows):
		msg = "对象不存在"
	case strings.Contains(msg, "UNIQUE constraint"):
		msg = "编号或名称已存在"
	case strings.Contains(msg, "FOREIGN KEY"):
		msg = "关联对象不存在"
	}
	c.AbortWithStatusJSON(400, gin.H{"error": msg})
}
func bind(c *gin.Context, in any) bool {
	if e := c.ShouldBindJSON(in); e != nil {
		fail(c, errors.New("请求格式错误，请检查字段类型和时间格式"))
		return false
	}
	return true
}
func ok(c *gin.Context) { c.JSON(200, gin.H{}) }
func finish(c *gin.Context, e error) {
	if e != nil {
		fail(c, e)
	} else {
		ok(c)
	}
}

// Let in-flight HTTP operations finish before replacing or deleting devices.
func (a *app) deviceAccess(c *gin.Context) {
	switch c.FullPath() {
	case "/api/people", "/api/people/generate", "/api/people/copy", "/api/people/delete", "/api/recognize", "/api/recognize/preview", "/api/records/replay":
		a.control.RLock()
		defer a.control.RUnlock()
	}
	c.Next()
}
