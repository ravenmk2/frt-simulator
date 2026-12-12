package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"time"
)

type simulator struct {
	ctx                    context.Context
	bin, dir, base, secret string
	client                 *http.Client
	cmd                    *exec.Cmd
}

func newSimulator(ctx context.Context, bin string) (*simulator, error) {
	path, err := filepath.Abs(bin)
	if err != nil {
		return nil, err
	}
	dir, err := os.MkdirTemp("", "frt-lab-*")
	if err != nil {
		return nil, err
	}
	jar, _ := cookiejar.New(nil)
	return &simulator{
		ctx: ctx, bin: path, dir: dir, secret: "Aa7-" + rand.Text(),
		client: &http.Client{Jar: jar, Timeout: 2 * time.Minute, Transport: &http.Transport{}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
	}, nil
}

func (s *simulator) start(initial bool) error {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return err
	}
	addr := l.Addr().String()
	s.base = "http://" + addr + "/api"
	if err = l.Close(); err != nil {
		return err
	}
	cmd := exec.CommandContext(s.ctx, s.bin, "-addr", addr, "-data", filepath.Join(s.dir, "data"))
	cmd.Dir = s.dir
	cmd.Stderr = os.Stderr
	if err = cmd.Start(); err != nil {
		return err
	}
	s.cmd = cmd
	var state struct{ Setup bool }
	if err = waitUntil(s.ctx, 20*time.Second, "simulator HTTP", func() bool { return s.call("/me", nil, &state) == nil }); err != nil {
		return err
	}
	login := fields{"username": "labadmin", "password": s.secret}
	if initial {
		if !state.Setup {
			return errors.New("refusing to use initialized simulator")
		}
		return s.call("/setup", login, nil)
	}
	return s.call("/login", login, nil)
}

func (s *simulator) kill() {
	s.client.CloseIdleConnections()
	if s.cmd != nil {
		_ = s.cmd.Process.Kill()
		_ = s.cmd.Wait()
		s.cmd = nil
	}
}

func (s *simulator) close() {
	s.kill()
	if err := os.RemoveAll(s.dir); err != nil {
		fmt.Fprintln(os.Stderr, err)
	}
}

func (s *simulator) call(path string, body, dst any) error {
	method := http.MethodGet
	var data []byte
	if body != nil {
		method = http.MethodPost
		var err error
		if data, err = json.Marshal(body); err != nil {
			return err
		}
	}
	req, err := http.NewRequestWithContext(s.ctx, method, s.base+path, bytes.NewReader(data))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := s.client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		var e struct{ Error string }
		_ = json.NewDecoder(res.Body).Decode(&e)
		return fmt.Errorf("%s %s: %s %s", method, path, res.Status, e.Error)
	}
	if dst != nil {
		return json.NewDecoder(res.Body).Decode(dst)
	}
	_, err = io.Copy(io.Discard, res.Body)
	return err
}

func waitUntil(ctx context.Context, d time.Duration, what string, ok func() bool) error {
	ctx, cancel := context.WithTimeout(ctx, d)
	defer cancel()
	for !ok() {
		select {
		case <-ctx.Done():
			return fmt.Errorf("waiting for %s: %w", what, ctx.Err())
		case <-time.After(200 * time.Millisecond):
		}
	}
	return nil
}

// Generate a valid, non-personal JPEG in memory. The same image is shared by all test subjects.
func picture() string {
	img := image.NewGray(image.Rect(0, 0, 320, 320))
	_, _ = rand.Read(img.Pix)
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, nil); err != nil {
		panic(err)
	}
	return "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(buf.Bytes())
}

type stats struct {
	Total, Connected, Online, Running, People, Records, Pending, Memory, DBSize, Goroutines int64
	CPU, Rate, Messages, Bytes, LatencyMs, Success                                          float64
}

func (s *simulator) deploy(b *broker, n, persons, rate int, check bool) ([]string, error) {
	var cfg fields
	if err := s.call("/defaults", nil, &cfg); err != nil {
		return nil, err
	}
	cfg["broker"] = b.url
	cfg["resume"] = true
	cfg["upload"] = 1
	if check {
		cfg["ackTimeout"] = 2
		cfg["heartbeat"] = 2
		cfg["onlineRetry"] = 2
		cfg["reconnect"] = 1
	}
	ids := make([]string, n)
	devices := make([]fields, n)
	for i := range ids {
		ids[i] = fmt.Sprintf("lab%06d", i+1)
		devices[i] = fields{"id": ids[i], "name": ids[i], "config": cfg}
	}
	for chunk := range slices.Chunk(devices, 100) {
		if err := s.call("/devices", fields{"devices": chunk}, nil); err != nil {
			return nil, err
		}
	}
	if persons > 0 {
		pic := picture()
		step := min(100, max(1, 10000/persons))
		seeded := 0
		for chunk := range slices.Chunk(ids, step) {
			if err := s.call("/people/generate", fields{"ids": chunk, "count": persons, "prefix": "p", "pic": pic}, nil); err != nil {
				return nil, err
			}
			seeded += len(chunk)
			if seeded%100 == 0 || seeded == n {
				logEvent("seed", fields{"devices": seeded, "people": seeded * persons, "jpegBase64Bytes": len(pic) - 23})
			}
		}
	}
	if err := s.call("/devices/action", fields{"ids": ids, "action": "start", "rate": rate}, nil); err != nil {
		return nil, err
	}
	return ids, s.await(n, persons*n, rate)
}

func (s *simulator) await(n, people, rate int) error {
	var last stats
	err := waitUntil(s.ctx, time.Duration(40+2*n/rate)*time.Second, "devices online", func() bool {
		return s.call("/stats", nil, &last) == nil && int(last.Online) == n && int(last.People) == people
	})
	logEvent("startup", last)
	return err
}
