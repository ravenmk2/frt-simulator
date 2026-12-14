package store

import (
	"cmp"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"sort"
)

const window = 1000

type sample struct {
	id      int64
	state   string
	latency int64
}

func (e *entry) loadRecords() error {
	var records, pending int
	if err := e.db.QueryRow("SELECT count(*),(SELECT count(*) FROM record WHERE state='pending') FROM record").Scan(&records, &pending); err != nil {
		return err
	}
	rows, err := e.db.Query("SELECT id,state,latency FROM record ORDER BY id DESC LIMIT ?", window)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	var recent []sample
	for rows.Next() {
		var x sample
		if err = rows.Scan(&x.id, &x.state, &x.latency); err != nil {
			return err
		}
		recent = append(recent, x)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	slices.Reverse(recent)
	e.meta.Lock()
	e.records, e.pending, e.recent = records, pending, recent
	e.meta.Unlock()
	return nil
}

type DeviceStats struct {
	ID      string
	Enabled bool
	Persons int
}
type Stats struct {
	Devices                   []DeviceStats
	Records, Pending, Running int
	Latency, Success          float64
	Size                      int64
}

func databaseSize(path string) int64 {
	var size int64
	for _, suffix := range []string{"", "-wal"} {
		if info, err := os.Stat(path + suffix); err == nil {
			size += info.Size()
		}
	}
	return size
}

// Snapshot never opens a device connection. Each device retains enough
// samples to reconstruct the fleet window even after deleting a device.
func (s *Store) Snapshot() Stats {
	s.gate.RLock()
	defer s.gate.RUnlock()
	var st Stats
	recent := make([]sample, 0, 2*window)
	st.Size = databaseSize(filepath.Join(s.Root, "simulator.db")) + databaseSize(filepath.Join(s.Root, "audit.db"))
	for _, e := range s.devices {
		e.meta.RLock()
		st.Devices = append(st.Devices, DeviceStats{e.device.ID, e.device.Enabled, e.device.Persons})
		st.Records += e.records
		st.Pending += e.pending
		for _, data := range e.tasks {
			var t struct{ State string }
			if json.Unmarshal([]byte(data), &t) == nil && t.State == "running" {
				st.Running++
			}
		}
		start := 0
		if len(recent) == window {
			start = sort.Search(len(e.recent), func(i int) bool { return e.recent[i].id > recent[window-1].id })
		}
		n := len(recent)
		recent = append(recent, e.recent[start:]...)
		e.meta.RUnlock()
		if len(recent) > n {
			slices.SortFunc(recent, func(a, b sample) int { return cmp.Compare(b.id, a.id) })
			recent = recent[:min(window, len(recent))]
		}
		st.Size += databaseSize(e.path)
	}
	slices.SortFunc(st.Devices, func(a, b DeviceStats) int { return cmp.Compare(a.ID, b.ID) })
	var sent, acked, pending int
	for _, x := range recent {
		switch x.state {
		case "acked":
			acked++
			st.Latency += float64(x.latency)
		case "sent":
			sent++
		case "pending":
			pending++
		}
	}
	st.Latency /= float64(max(1, acked))
	st.Success = 100 * float64(sent+acked) / float64(max(1, sent+acked+pending))
	return st
}
