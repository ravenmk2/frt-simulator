package terminal

import (
	"context"
	"sync"
	"time"

	"github.com/ravenmk2/frt-simulator/internal/store"
)

type Status struct {
	State string `json:"state"`
	Error string `json:"error"`
}

// Manager owns the lifecycle of all sessions. The limiter is shared across
// startup, operator actions and retries after a broker outage.
type Manager struct {
	db      *store.Store
	mu      sync.RWMutex
	devices map[string]*session
	closed  bool
	wg      sync.WaitGroup
	rate    *time.Ticker
}

func New(db *store.Store, connectsPerSecond int) *Manager {
	return &Manager{db: db, devices: make(map[string]*session), rate: time.NewTicker(interval(connectsPerSecond))}
}

func interval(rate int) time.Duration {
	return time.Second / time.Duration(min(max(rate, 1), 100000))
}

func (m *Manager) SetRate(rate int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if rate > 0 && !m.closed {
		m.rate.Reset(interval(rate))
	}
}

type session struct {
	manager      *Manager
	id, name     string
	ctx          context.Context
	cancel       context.CancelFunc
	done         chan struct{}
	wake         chan struct{}
	reboot       chan struct{}
	singleReplay chan replayRequest
	mu           sync.RWMutex
	config       store.Config
	status       Status
	lastTime     time.Time
	lastPerson   string
}

func (m *Manager) Sync(d store.Device) {
	if !d.Enabled {
		m.Remove(d.ID)
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return
	}

	var previous <-chan struct{}
	if old := m.devices[d.ID]; old != nil {
		old.cancel()
		previous = old.done
	}
	if d.Name == "" {
		d.Name = d.ID
	}
	if d.Config.BeginTime == "" {
		d.Config.BeginTime = time.Now().Add(time.Duration(d.Config.Offset) * time.Second).Format(deviceTime)
	}
	ctx, cancel := context.WithCancel(context.Background())
	s := &session{
		manager: m, id: d.ID, name: d.Name, config: d.Config, ctx: ctx, cancel: cancel,
		done: make(chan struct{}), wake: make(chan struct{}, 1), reboot: make(chan struct{}, 1),
		status: Status{State: "connecting"}, singleReplay: make(chan replayRequest),
	}
	m.devices[d.ID] = s
	m.wg.Go(func() {
		defer close(s.done)
		// Never connect two clients using the same client ID, even when
		// operators restart the same device several times in quick succession.
		if previous != nil {
			<-previous
		}
		s.run()
	})
}

func (m *Manager) get(id string) *session {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.devices[id]
}

func (m *Manager) Reboot(id string) {
	if s := m.get(id); s != nil {
		signal(s.reboot)
	}
}

func signal(ch chan struct{}) {
	select {
	case ch <- struct{}{}:
	default:
	}
}

func (m *Manager) Remove(id string) {
	m.mu.Lock()
	s := m.devices[id]
	if s != nil {
		s.cancel()
	}
	m.mu.Unlock()
	if s == nil {
		return
	}
	<-s.done
	m.mu.Lock()
	if m.devices[id] == s {
		delete(m.devices, id)
	}
	m.mu.Unlock()
}

func (m *Manager) Close() {
	m.mu.Lock()
	m.closed = true
	m.rate.Stop()
	for _, s := range m.devices {
		s.cancel()
	}
	m.mu.Unlock()
	m.wg.Wait()
}

func (m *Manager) Status(id string) Status {
	if s := m.get(id); s != nil {
		s.mu.RLock()
		defer s.mu.RUnlock()
		return s.status
	}
	return Status{State: "stopped"}
}

func (m *Manager) Online(id string) bool { return m.Status(id).State == "online" }

func (s *session) setState(state, detail string) {
	s.mu.Lock()
	s.status = Status{State: state, Error: detail}
	s.mu.Unlock()
}

func (s *session) reportError(detail string) {
	s.mu.Lock()
	s.status.Error = detail
	s.mu.Unlock()
}

func (s *session) cfg() store.Config {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.config
}

func (s *session) now() time.Time {
	return time.Now().Add(time.Duration(s.cfg().Offset) * time.Second)
}

func pause(ctx context.Context, d time.Duration) bool {
	if d <= 0 {
		return ctx.Err() == nil
	}
	select {
	case <-ctx.Done():
		return false
	case <-time.After(d):
		return true
	}
}

func (s *session) run() {
	defer s.setState("stopped", "")
	if err := s.cfg().Validate(); err != nil {
		s.setState("retrying", err.Error())
		<-s.ctx.Done()
		return
	}
	for s.ctx.Err() == nil {
		select {
		case <-s.ctx.Done():
			return
		case <-s.manager.rate.C:
		}
		s.setState("connecting", "")
		err := s.connect()
		if s.ctx.Err() != nil {
			return
		}
		cfg := s.cfg()
		if err == nil {
			s.setState("connecting", "")
			pause(s.ctx, time.Duration(cfg.RebootMs)*time.Millisecond)
		} else {
			s.setState("retrying", err.Error())
			select {
			case <-s.ctx.Done():
				return
			case <-s.reboot:
			case <-time.After(time.Duration(max(cfg.Reconnect, 1)) * time.Second):
			}
		}
	}
}
