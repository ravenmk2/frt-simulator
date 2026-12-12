// Command lab runs an isolated loopback MQTT broker and platform, optionally
// starting a simulator binary in a new temporary directory.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"time"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if err := run(ctx); err != nil && !errors.Is(err, context.Canceled) {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func logEvent(event string, data any) {
	_ = json.NewEncoder(os.Stdout).Encode(fields{"time": time.Now().Format(time.RFC3339Nano), "event": event, "data": data})
}

func run(ctx context.Context) error {
	bin := flag.String("sim", "", "simulator executable (empty for broker only)")
	check := flag.Bool("check", false, "run integration checks on two fresh devices instead of load")
	port := flag.Int("port", 0, "loopback MQTT port (0 selects a free port)")
	n := flag.Int("devices", 10, "number of connected devices")
	people := flag.Int("people", 100, "people per device")
	rate := flag.Int("rate", 100, "device starts per second")
	plan := flag.String("stages", "10:0:30s", "active devices:picture percent:duration, comma separated")
	minMS := flag.Int("min-ms", 1000, "shortest interval between events per device")
	maxMS := flag.Int("max-ms", 3000, "longest interval between events per device")
	interval := flag.Duration("sample", 10*time.Second, "stats interval")
	var p policy
	flag.DurationVar(&p.delay, "delay", 0, "delay before sending Online-Ack and PushAck")
	flag.Int64Var(&p.dropEvery, "drop-every", 0, "drop every Nth PushAck (0 disables)")
	flag.Int64Var(&p.skipOnline, "skip-online", 0, "skip first N Online-Ack responses")
	flag.Int64Var(&p.skipPush, "skip-push", 0, "skip first N PushAck responses")
	flag.Parse()
	if *check {
		if *bin == "" {
			return errors.New("-check requires -sim")
		}
		*n, *people = 2, 0
		p = policy{delay: 50 * time.Millisecond, skipOnline: 1, skipPush: 1}
	}
	if *n < 1 || *rate < 1 || *minMS <= 0 || *minMS > *maxMS || *interval <= 0 || p.delay < 0 || p.dropEvery < 0 || p.skipOnline < 0 || p.skipPush < 0 {
		return errors.New("invalid counts, timing or loss policy")
	}
	var stages []stage
	if *bin != "" && !*check {
		if *people < 1 {
			return errors.New("load requires -people >= 1")
		}
		var err error
		stages, err = parseStages(*plan, *n)
		if err != nil {
			return err
		}
	}
	b, err := startBroker(*port, p)
	if err != nil {
		return err
	}
	defer b.close()
	logEvent("broker", fields{"url": b.url, "delay": p.delay.String(), "dropEvery": p.dropEvery, "skipOnline": p.skipOnline, "skipPush": p.skipPush})
	defer func() { logEvent("final", b.stats()) }()
	if *bin == "" {
		ticker := time.NewTicker(*interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-ticker.C:
				logEvent("counts", b.stats())
			}
		}
	}
	s, err := newSimulator(ctx, *bin)
	if err != nil {
		return err
	}
	defer s.close()
	if err = s.start(true); err != nil {
		return err
	}
	logEvent("config", fields{"devices": *n, "peoplePerDevice": *people, "minMs": *minMS, "maxMs": *maxMS, "rate": *rate, "stages": stages})
	ids, err := s.deploy(b, *n, *people, *rate, *check)
	if err != nil {
		return err
	}
	if *check {
		return s.verify(b, ids)
	}
	for _, stage := range stages {
		if err := s.load(b, ids, stage, *minMS, *maxMS, *interval); err != nil {
			return err
		}
	}
	return nil
}

type stage struct {
	Active, Picture int
	Duration        time.Duration
}

func parseStages(raw string, n int) ([]stage, error) {
	var out []stage
	for _, s := range strings.Split(raw, ",") {
		parts := strings.Split(s, ":")
		if len(parts) != 3 {
			return nil, fmt.Errorf("invalid stage %q", s)
		}
		a, e1 := strconv.Atoi(parts[0])
		p, e2 := strconv.Atoi(parts[1])
		d, e3 := time.ParseDuration(parts[2])
		if e1 != nil || e2 != nil || e3 != nil || a < 1 || a > n || p < 0 || p > 100 || d <= 0 {
			return nil, fmt.Errorf("invalid stage %q", s)
		}
		out = append(out, stage{a, p, d})
	}
	return out, nil
}

func (s *simulator) load(b *broker, ids []string, stage stage, minMS, maxMS int, interval time.Duration) error {
	var initial stats
	if err := s.call("/stats", nil, &initial); err != nil {
		return err
	}
	before := b.stats()
	logEvent("stage", stage)
	start := time.Now()
	task := fields{"name": "lab", "mode": "random", "minMs": minMS, "maxMs": maxMS, "success": 100, "picture": stage.Picture, "direction": "entr", "staggerMs": 0}
	if err := s.call("/tasks", fields{"ids": ids[:stage.Active], "task": task}, nil); err != nil {
		return err
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	timer := time.NewTimer(max(0, time.Until(start.Add(stage.Duration))))
	defer timer.Stop()
	low := initial.Online
	var peak, peakPending int64
	var last stats
	sample := func() error {
		if err := s.call("/stats", nil, &last); err != nil {
			return err
		}
		low = min(low, last.Online)
		peak = max(peak, last.Memory)
		peakPending = max(peakPending, last.Pending)
		c := b.stats()
		info := b.server.Info.Clone()
		logEvent("sample", fields{"sim": last, "platform": c, "clients": info.ClientsConnected, "rxBytes": info.BytesReceived, "txBytes": info.BytesSent, "mqttDropped": info.MessagesDropped})
		return nil
	}
loop:
	for {
		select {
		case <-s.ctx.Done():
			return s.ctx.Err()
		case <-ticker.C:
			if err := sample(); err != nil {
				return err
			}
		case <-timer.C:
			break loop
		}
	}
	if err := sample(); err != nil {
		return err
	}
	var tasks []struct{ ID, Failed, Count int64 }
	if err := s.call("/tasks", nil, &tasks); err != nil {
		return err
	}
	if len(tasks) != stage.Active {
		return fmt.Errorf("started %d tasks, want %d", len(tasks), stage.Active)
	}
	keys := make([]int64, len(tasks))
	for i, t := range tasks {
		keys[i] = t.ID
	}
	if err := s.call("/tasks/action", fields{"ids": keys, "action": "stop"}, nil); err != nil {
		return err
	}
	elapsed := time.Since(start).Seconds()
	err := waitUntil(s.ctx, 45*time.Second, "queued reports and acknowledgements", func() bool {
		c := b.stats()
		return s.call("/stats", nil, &last) == nil && last.Running == 0 && last.Pending == 0 && c.PushACK == c.PushReply
	})
	if err != nil {
		return err
	}
	if err = s.call("/tasks", nil, &tasks); err != nil {
		return err
	}
	var failures, taskCount int64
	for _, t := range tasks {
		failures += t.Failed
		taskCount += t.Count
	}
	c := b.stats()
	sent := c.Records - before.Records
	pictures := c.Pictures - before.Pictures
	unique := last.Records - initial.Records
	logEvent("result", fields{"seconds": elapsed, "records": unique, "reports": sent, "pictures": pictures, "recordsPerSecond": float64(unique) / elapsed, "taskCount": taskCount, "failures": failures, "minOnline": low, "peakMemory": peak, "peakPending": peakPending, "newOnline": c.Online - before.Online, "lostAcks": c.Dropped - before.Dropped, "final": last})
	if c.Invalid != before.Invalid || failures > 0 || sent == 0 || sent < unique || low != int64(len(ids)) || stage.Picture == 0 && pictures > 0 || stage.Picture == 100 && pictures != sent {
		return errors.New("load assertions failed, see result")
	}
	return s.call("/tasks/action", fields{"ids": keys, "action": "delete"}, nil)
}
