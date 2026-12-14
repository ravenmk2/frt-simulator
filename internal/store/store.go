// Package store implements durable simulator state on SQLite.
package store

import (
	"container/list"
	"database/sql"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
)

//go:embed schema/simulator.sql
var simulatorSchema string

//go:embed schema/device.sql
var deviceSchema string

//go:embed schema/audit.sql
var auditSchema string

const DefaultDeviceLimit = 1000

type Store struct {
	*sql.DB // Simulator management only.
	Audit   *sql.DB
	Root    string

	// Batch changes hold gate exclusively. A lease holds a read lock and
	// serializes work on its own device until all results have been consumed.
	gate      sync.RWMutex
	devices   map[string]*entry
	closed    bool
	cleanup   sync.WaitGroup
	poolMu    sync.Mutex
	slots     chan struct{}
	idle      list.List
	openFiles int
	sequences map[string]*sequence

	blobMu     sync.RWMutex
	cache      map[string]string
	cacheSize  int
	logMu      sync.Mutex
	messages   []Message
	sequence   uint64
	traffic    uint64
	recognized uint64
}

type entry struct {
	mu               sync.Mutex   // Serialize database operations and their cache updates.
	meta             sync.RWMutex // Snapshots do not queue behind connection acquisition or disk I/O.
	path             string
	device           Device
	tasks            map[int64]string
	records, pending int
	recent           []sample
	db               *sql.DB
	idle             *list.Element
	closing          <-chan struct{}
}

func Open(root string) (*Store, error) {
	return OpenWithLimit(root, DefaultDeviceLimit)
}

// OpenWithLimit bounds the total number of open device databases, including idle ones.
func OpenWithLimit(root string, deviceLimit int) (*Store, error) {
	if deviceLimit < 1 {
		return nil, errors.New("device-db-limit must be positive")
	}
	dir, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	if err = os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	db, err := openDB(filepath.Join(dir, "simulator.db"), simulatorSchema)
	if err != nil {
		return nil, err
	}
	for _, name := range []string{"blobs/sha256", "tmp", "logs", "trash", "devices"} {
		if err = os.MkdirAll(filepath.Join(dir, name), 0700); err != nil {
			_ = db.Close()
			return nil, err
		}
	}
	s := &Store{
		DB: db, Root: dir, cache: map[string]string{},
		devices: map[string]*entry{}, slots: make(chan struct{}, deviceLimit),
		sequences: map[string]*sequence{"record": {}, "task": {}},
	}
	s.Audit, err = openDB(filepath.Join(dir, "audit.db"), auditSchema)
	if err == nil {
		err = s.recoverBatch()
	}
	if err == nil {
		err = s.discover()
	}
	if err != nil {
		_ = s.Close()
		return nil, err
	}
	return s, nil
}

// schema is supplied only for creation or the two top-level databases.
// Never silently recreate a missing or empty device database on a cache miss.
func openDB(path, schema string) (*sql.DB, error) {
	info, statErr := os.Stat(path)
	create := errors.Is(statErr, os.ErrNotExist)
	if statErr != nil && (!create || schema == "") {
		return nil, statErr
	}
	if !create {
		if info.Size() == 0 {
			return nil, fmt.Errorf("empty database: %s", path)
		}
		schema = ""
	}
	db, err := sql.Open(driverName, path)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	if err = initialize(db, schema); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("open %s: %w", path, err)
	}
	return db, nil
}
func initialize(db *sql.DB, schema string) error {
	for _, q := range []string{"PRAGMA busy_timeout=5000", "PRAGMA journal_mode=WAL", "PRAGMA synchronous=NORMAL", "PRAGMA foreign_keys=ON"} {
		if _, err := db.Exec(q); err != nil {
			return err
		}
	}
	if schema != "" {
		return write(db, func(tx *sql.Tx) error { _, err := tx.Exec(schema); return err })
	}
	return nil
}

func (s *Store) Close() error {
	s.gate.Lock()
	defer s.gate.Unlock()
	s.closed = true
	s.cleanup.Wait()
	err := s.DB.Close()
	if s.Audit != nil {
		err = errors.Join(err, s.Audit.Close())
	}
	for s.idle.Len() > 0 {
		err = errors.Join(err, s.detach(s.idle.Front().Value.(*entry)))
	}
	return err
}

// acquire pins a device and its connection against deletion and eviction.
func (s *Store) acquire(id string) (*entry, func(), error) {
	s.gate.RLock()
	d := s.devices[id]
	if d == nil || s.closed {
		s.gate.RUnlock()
		return nil, nil, sql.ErrNoRows
	}
	d.mu.Lock()
	if err := s.pin(d); err != nil {
		d.mu.Unlock()
		s.gate.RUnlock()
		return nil, nil, err
	}
	return d, func() { s.unpin(d); d.mu.Unlock(); s.gate.RUnlock() }, nil
}

func (s *Store) pin(d *entry) error { return s.connect(d, "") }

// Only accounting and LRU updates need the pool lock. Closing the final
// connection can checkpoint a WAL, so do that outside the critical section.
func (s *Store) connect(d *entry, schema string) error {
	s.slots <- struct{}{}
	s.poolMu.Lock()
	if d.idle != nil {
		s.idle.Remove(d.idle)
		d.idle = nil
		s.poolMu.Unlock()
		return nil
	}
	var victim *sql.DB
	var done chan struct{}
	if s.openFiles == cap(s.slots) {
		v := s.idle.Front().Value.(*entry)
		victim = s.unlink(v)
		done = make(chan struct{})
		v.closing = done
	}
	s.openFiles++
	wait := d.closing
	d.closing = nil
	s.poolMu.Unlock()
	var err error
	if victim != nil {
		err = victim.Close()
		close(done)
	}
	if wait != nil {
		<-wait
	}
	if err == nil {
		d.db, err = openDB(d.path, schema)
	}
	if err != nil {
		s.poolMu.Lock()
		s.openFiles--
		s.poolMu.Unlock()
		<-s.slots
	}
	return err
}

func (s *Store) unpin(d *entry) {
	s.poolMu.Lock()
	d.idle = s.idle.PushBack(d)
	s.poolMu.Unlock()
	<-s.slots
}

func (s *Store) unlink(d *entry) *sql.DB {
	s.idle.Remove(d.idle)
	s.openFiles--
	db := d.db
	d.idle, d.db = nil, nil
	return db
}

// detach is only called under the exclusive gate or during startup.
func (s *Store) detach(d *entry) error {
	if d.idle == nil {
		return nil
	}
	return s.unlink(d).Close()
}

type sequence struct {
	mu        sync.Mutex
	next, end int64
}

func (s *Store) nextID(name string) (int64, error) {
	seq := s.sequences[name]
	seq.mu.Lock()
	defer seq.mu.Unlock()
	if seq.next == seq.end {
		const block = 1024
		var end int64
		err := s.QueryRow("UPDATE sequence SET high_water=high_water+? WHERE name=? RETURNING high_water", block, name).Scan(&end)
		if err != nil {
			return 0, err
		}
		seq.next, seq.end = end-block, end
	}
	seq.next++
	return seq.next, nil
}

func (s *Store) Write(fn func(*sql.Tx) error) error { return write(s.DB, fn) }
func write(db *sql.DB, fn func(*sql.Tx) error) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err = fn(tx); err != nil {
		return err
	}
	return tx.Commit()
}
func JSON(value any) string {
	b, err := json.Marshal(value)
	if err != nil {
		panic(err)
	}
	return string(b)
}

type scanner interface{ Scan(...any) error }

var ErrInvalid = errors.New("参数无效")
