package store

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const maxPicture = 1 << 20
const cacheBudget = 32 << 20

// Download only explicitly addressed HTTP(S) images. Resolve and check the
// actual endpoint on each dial, including redirects. LAN object stores are valid.
var photoClient = &http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{
	MaxIdleConns: 20, IdleConnTimeout: 30 * time.Second,
	DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(address)
		if err != nil {
			return nil, err
		}
		ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
		if err != nil {
			return nil, err
		}
		var dialer net.Dialer
		for _, ip := range ips {
			if !ip.IsGlobalUnicast() || ip.Unmap().IsLoopback() || ip.Unmap().IsLinkLocalUnicast() {
				continue
			}
			conn, e := dialer.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
			if e == nil {
				return conn, nil
			}
		}
		return nil, errors.New("无法访问照片地址")
	},
}}

func readImage(data, uri string) ([]byte, error) {
	var b []byte
	var err error
	if data != "" {
		if strings.HasPrefix(data, "data:") {
			_, data, _ = strings.Cut(data, ",")
		}
		if len(data) > base64.StdEncoding.EncodedLen(maxPicture) {
			return nil, errors.New("图片过大")
		}
		b, err = base64.StdEncoding.DecodeString(data)
	} else if uri != "" {
		resp, e := photoClient.Get(uri)
		if e != nil {
			return nil, errors.New("照片下载失败")
		}
		defer func() { _ = resp.Body.Close() }()
		if resp.StatusCode != http.StatusOK {
			return nil, fmt.Errorf("照片服务器返回 %d", resp.StatusCode)
		}
		b, err = io.ReadAll(io.LimitReader(resp.Body, maxPicture+1))
	}
	if err != nil || len(b) == 0 || len(b) > maxPicture {
		return nil, errors.New("照片为空、超过 1 MiB 或编码错误")
	}
	if _, _, err = image.DecodeConfig(bytes.NewReader(b)); err != nil {
		return nil, errors.New("请使用 JPEG 或 PNG 照片")
	}
	return b, nil
}
func digest(b []byte) string { return fmt.Sprintf("%x", sha256.Sum256(b)) }
func (s *Store) BlobPath(hash string) (string, error) {
	if _, err := hex.DecodeString(hash); len(hash) != 64 || err != nil {
		return "", ErrInvalid
	}
	return filepath.Join(s.Root, "blobs", "sha256", hash[:2], hash[2:4], hash), nil
}

func (s *Store) PutPhoto(pic string) (string, error) {
	b, err := readImage(pic, "")
	if err != nil {
		return "", err
	}
	return s.putBytes(b)
}
func (s *Store) putBytes(b []byte) (string, error) {
	hash := digest(b)
	path, _ := s.BlobPath(hash)
	s.blobMu.Lock()
	defer s.blobMu.Unlock()
	if stat, err := os.Stat(path); err == nil && stat.Size() == int64(len(b)) {
		return hash, nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return "", err
	}
	f, err := os.CreateTemp(filepath.Join(s.Root, "tmp"), "photo-*")
	if err != nil {
		return "", err
	}
	defer func() { _ = os.Remove(f.Name()) }()
	_, err = f.Write(b)
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = os.Rename(f.Name(), path)
	}
	return hash, err
}
func (s *Store) ReadPhoto(hash string) (string, error) {
	if hash == "" {
		return "", nil
	}
	path, err := s.BlobPath(hash)
	if err != nil {
		return "", err
	}
	s.blobMu.RLock()
	v, ok := s.cache[hash]
	s.blobMu.RUnlock()
	if ok {
		return v, nil
	}
	s.blobMu.Lock()
	defer s.blobMu.Unlock()
	if v, ok = s.cache[hash]; ok {
		return v, nil
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	v = "data:" + http.DetectContentType(b) + ";base64," + base64.StdEncoding.EncodeToString(b)
	for k, old := range s.cache {
		if s.cacheSize+len(v) <= cacheBudget {
			break
		}
		delete(s.cache, k)
		s.cacheSize -= len(old)
	}
	s.cache[hash] = v
	s.cacheSize += len(v)
	return v, nil
}

type StorageStats struct {
	Blobs   int      `json:"blobs"`
	Bytes   int64    `json:"bytes"`
	Unused  int      `json:"unused"`
	Removed int      `json:"removed"`
	Corrupt []string `json:"corrupt"`
}

// A GC pass takes a stable reference snapshot. A missing/unreadable device
// aborts the pass before any file is removed.
func (s *Store) references(refs map[string]bool) error {
	s.gate.RLock()
	defer s.gate.RUnlock()
	if s.closed {
		return errors.New("store closed")
	}
	for _, e := range s.devices {
		if err := s.deviceRefs(e, refs); err != nil {
			return err
		}
	}
	return nil
}
func (s *Store) deviceRefs(e *entry, refs map[string]bool) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if _, err := os.Stat(e.path); err != nil {
		return err
	}
	if err := s.pin(e); err != nil {
		return err
	}
	defer s.unpin(e)
	rows, err := e.db.Query("SELECT blob FROM person WHERE blob<>'' UNION SELECT blob FROM record WHERE blob<>''")
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var h string
		if err = rows.Scan(&h); err != nil {
			return err
		}
		refs[h] = true
	}
	return rows.Err()
}
func (s *Store) Storage(action string) (StorageStats, error) {
	stats := StorageStats{Corrupt: []string{}}
	if action == "gc" {
		s.blobMu.Lock()
		defer s.blobMu.Unlock()
	}
	refs := map[string]bool{}
	if err := s.references(refs); err != nil {
		return stats, err
	}
	err := filepath.WalkDir(filepath.Join(s.Root, "blobs", "sha256"), func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		h := entry.Name()
		expected, e := s.BlobPath(h)
		if e != nil || path != expected || !entry.Type().IsRegular() {
			return nil
		}
		info, e := entry.Info()
		if e != nil {
			return e
		}
		stats.Blobs++
		stats.Bytes += info.Size()
		if action == "check" {
			b, e := os.ReadFile(path)
			if e != nil || digest(b) != h {
				stats.Corrupt = append(stats.Corrupt, h)
			}
		}
		if !refs[h] {
			stats.Unused++
			if action == "gc" && time.Since(info.ModTime()) >= time.Hour {
				if err = os.Remove(path); err != nil {
					return err
				}
				s.cacheSize -= len(s.cache[h])
				delete(s.cache, h)
				stats.Removed++

			}
		}
		delete(refs, h)
		return nil
	})
	if action == "check" {
		for h := range refs {
			stats.Corrupt = append(stats.Corrupt, h)
		}
	}
	return stats, err
}
