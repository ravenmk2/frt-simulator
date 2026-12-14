package server

import (
	"runtime"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
)

type liveDevice struct {
	ID      string `json:"id"`
	State   string `json:"state"`
	Error   string `json:"error"`
	Enabled bool   `json:"enabled"`
	Persons int    `json:"persons"`
}
type monitor struct {
	sync.RWMutex
	stats   gin.H
	devices []liveDevice
}

func (a *app) collect() {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	prev := time.Now().Add(-time.Second)
	cpu := cpuSeconds()
	var seq, traffic, events uint64
	for {
		now := time.Now()
		span := now.Sub(prev).Seconds()
		prev = now
		current := cpuSeconds()
		percent := max(0.0, (current-cpu)*100/span)
		cpu = current
		n, bytes, count := a.db.Counters()
		stats := gin.H{"rate": float64(count-events) / span, "messages": float64(n-seq) / span, "bytes": float64(bytes-traffic) / span, "cpu": percent, "goroutines": runtime.NumGoroutine()}
		seq, traffic, events = n, bytes, count
		devices := []liveDevice{}
		online, connected, people := 0, 0, 0
		snapshot := a.db.Snapshot()
		for _, v := range snapshot.Devices {
			d := liveDevice{ID: v.ID, Enabled: v.Enabled, Persons: v.Persons}
			status := a.manager.Status(d.ID)
			d.State = status.State
			d.Error = status.Error
			if d.State == "online" {
				online++
			}
			if d.State == "online" || d.State == "waiting" {
				connected++
			}
			people += d.Persons
			devices = append(devices, d)
		}
		stats["total"] = len(devices)
		stats["online"] = online
		stats["connected"] = connected
		stats["people"] = people
		stats["running"] = snapshot.Running
		stats["records"] = snapshot.Records
		stats["pending"] = snapshot.Pending
		stats["latencyMs"] = snapshot.Latency
		stats["success"] = snapshot.Success
		var memory runtime.MemStats
		runtime.ReadMemStats(&memory)
		stats["memory"] = memory.Alloc
		stats["dbSize"] = snapshot.Size
		a.metrics.Lock()
		a.metrics.stats = stats
		a.metrics.devices = devices
		a.metrics.Unlock()
		select {
		case <-a.ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
func (a *app) snapshot() (gin.H, []liveDevice) {
	a.metrics.RLock()
	defer a.metrics.RUnlock()
	return a.metrics.stats, a.metrics.devices
}
func (a *app) stats(c *gin.Context) { stats, _ := a.snapshot(); c.JSON(200, stats) }
func (a *app) ws(c *gin.Context) {
	upgrader := websocket.Upgrader{HandshakeTimeout: 5 * time.Second}
	ws, e := upgrader.Upgrade(c.Writer, c.Request, nil)
	if e != nil {
		return
	}
	defer func() { _ = ws.Close() }()
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	prev := map[string]liveDevice{}
	var seq uint64
	id := c.Query("deviceId")
	ws.SetReadLimit(1024)
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			if _, _, e := ws.ReadMessage(); e != nil {
				return
			}
		}
	}()
	for {
		if _, e = a.current(c); e != nil {
			return
		}
		stats, devices := a.snapshot()
		changes := []liveDevice{}
		next := make(map[string]liveDevice, len(devices))
		for _, d := range devices {
			if prev[d.ID] != d {
				changes = append(changes, d)
			}
			next[d.ID] = d
		}
		prev = next
		msgs, cursor := a.db.Messages(seq, id)
		seq = cursor
		_ = ws.SetWriteDeadline(time.Now().Add(5 * time.Second))
		if ws.WriteJSON(gin.H{"stats": stats, "devices": changes, "messages": msgs}) != nil {
			return
		}
		select {
		case <-a.ctx.Done():
			return
		case <-done:
			return
		case <-ticker.C:
		}
	}
}
