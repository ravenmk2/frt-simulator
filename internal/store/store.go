// Package store implements durable simulator state on SQLite.
package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// Store owns one serialized SQLite writer. Short explicit transactions also
// make per-connection pragmas consistent for both supported SQLite drivers.
type Store struct {
	*sql.DB
	Root       string
	blobMu     sync.RWMutex
	cache      map[string]string
	cacheSize  int
	logMu      sync.Mutex
	messages   []Message
	sequence   uint64
	traffic    uint64
	recognized uint64
}

func Open(root string) (*Store, error) {
	dir, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	for _, name := range []string{"blobs/sha256", "tmp", "logs"} {
		if err = os.MkdirAll(filepath.Join(dir, name), 0700); err != nil {
			return nil, err
		}
	}
	db, err := sql.Open(driverName, filepath.Join(dir, "simulator.db"))
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	for _, q := range []string{"PRAGMA busy_timeout=5000", "PRAGMA journal_mode=WAL", "PRAGMA synchronous=NORMAL", "PRAGMA foreign_keys=ON", schema} {
		if _, err = db.Exec(q); err != nil {
			_ = db.Close()
			return nil, fmt.Errorf("initialize store: %w", err)
		}
	}
	return &Store{DB: db, Root: dir, cache: map[string]string{}}, nil
}

func (s *Store) Write(fn func(*sql.Tx) error) error {
	tx, err := s.Begin()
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

const schema = `
CREATE TABLE IF NOT EXISTS users(id INTEGER PRIMARY KEY,username TEXT NOT NULL UNIQUE COLLATE NOCASE,password TEXT NOT NULL,role TEXT NOT NULL,disabled INTEGER NOT NULL DEFAULT 0);
CREATE TABLE IF NOT EXISTS sessions(token TEXT PRIMARY KEY,user_id INTEGER NOT NULL REFERENCES users ON DELETE CASCADE,expires INTEGER NOT NULL);
CREATE TABLE IF NOT EXISTS audit(id INTEGER PRIMARY KEY,time INTEGER NOT NULL,username TEXT NOT NULL,action TEXT NOT NULL,target TEXT NOT NULL,result TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS groups(id TEXT PRIMARY KEY,name TEXT NOT NULL UNIQUE);
CREATE TABLE IF NOT EXISTS templates(id TEXT PRIMARY KEY,name TEXT NOT NULL UNIQUE,config TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS devices(id TEXT PRIMARY KEY,name TEXT NOT NULL,group_id TEXT REFERENCES groups ON DELETE SET NULL,template_id TEXT REFERENCES templates ON DELETE SET NULL,config TEXT NOT NULL,enabled INTEGER NOT NULL DEFAULT 0,persons INTEGER NOT NULL DEFAULT 0,seq INTEGER NOT NULL DEFAULT 0);
CREATE TABLE IF NOT EXISTS people(device TEXT NOT NULL REFERENCES devices ON DELETE CASCADE,custom TEXT NOT NULL,num INTEGER NOT NULL,name TEXT NOT NULL,blob TEXT NOT NULL,updated INTEGER NOT NULL,data TEXT NOT NULL,PRIMARY KEY(device,custom),UNIQUE(device,num));
CREATE INDEX IF NOT EXISTS by_photo ON people(blob) WHERE blob<>'';
CREATE TRIGGER IF NOT EXISTS add_person AFTER INSERT ON people BEGIN UPDATE devices SET persons=persons+1,seq=MAX(seq,new.num) WHERE id=new.device; END;
CREATE TRIGGER IF NOT EXISTS del_person AFTER DELETE ON people BEGIN UPDATE devices SET persons=persons-1 WHERE id=old.device; END;
CREATE TABLE IF NOT EXISTS records(id INTEGER PRIMARY KEY AUTOINCREMENT,device TEXT NOT NULL REFERENCES devices ON DELETE CASCADE,kind TEXT NOT NULL,custom TEXT NOT NULL,name TEXT NOT NULL,blob TEXT NOT NULL,stamp INTEGER NOT NULL,state TEXT NOT NULL,attempts INTEGER NOT NULL DEFAULT 0,sent INTEGER,latency INTEGER NOT NULL DEFAULT 0,data TEXT NOT NULL);
CREATE INDEX IF NOT EXISTS records_device ON records(device,id);
CREATE INDEX IF NOT EXISTS records_range ON records(device,kind,stamp);
CREATE INDEX IF NOT EXISTS records_pending ON records(device,id) WHERE state='pending';
CREATE INDEX IF NOT EXISTS records_photo ON records(blob) WHERE blob<>'';
CREATE TABLE IF NOT EXISTS tasks(id INTEGER PRIMARY KEY AUTOINCREMENT,device TEXT NOT NULL REFERENCES devices ON DELETE CASCADE,data TEXT NOT NULL);
PRAGMA user_version=1;`

func unix(ms int64) time.Time { return time.UnixMilli(ms).UTC() }
