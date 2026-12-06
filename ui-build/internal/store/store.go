// Package store is the only code of the ui that writes files. It writes JSON
// files into the one data directory it is opened with (/data in the image),
// each by a temporary file in the same directory that is then renamed, so a
// reader or a crash never leaves half a file. Nothing else in the program
// creates, changes or removes a file: a test (readonly_test.go in the main
// package) fails when a write call appears outside this package.
package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// Store writes and reads JSON files in one directory.
type Store struct {
	dir string
	mu  sync.Mutex
}

const tmpPrefix = ".tmp-"

// Open makes the directory if it is missing and, when the program runs as
// root and the directory is owned by root (Docker creates a missing bind-mount
// source as root), gives it to uid:gid, as the nfs and iscsi images do with
// their data directories. Temporary files left by an interrupted write are
// removed.
func Open(dir string, uid, gid int) (*Store, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	if os.Getuid() == 0 && uid >= 0 {
		if st, err := os.Stat(dir); err == nil && ownerUID(st) == 0 && uid != 0 {
			if err := os.Chown(dir, uid, gid); err != nil {
				return nil, fmt.Errorf("chown %s: %w", dir, err)
			}
		}
	}
	if ents, err := os.ReadDir(dir); err == nil {
		for _, e := range ents {
			if strings.HasPrefix(e.Name(), tmpPrefix) {
				_ = os.Remove(filepath.Join(dir, e.Name()))
			}
		}
	}
	return &Store{dir: dir}, nil
}

// Dir is the data directory.
func (s *Store) Dir() string { return s.dir }

// Sub opens a directory below the data directory, made if it is missing.
// rel is plain names joined by "/"; none may be empty, start with a dot or
// hold a path separator of its own, so it cannot lead out of the directory.
func (s *Store) Sub(rel string) (*Store, error) {
	dir := s.dir
	for _, part := range strings.Split(rel, "/") {
		if part == "" || strings.HasPrefix(part, ".") || part != filepath.Base(part) || strings.ContainsAny(part, `\:`) {
			return nil, fmt.Errorf("store: %q is not a path of plain names", rel)
		}
		dir = filepath.Join(dir, part)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	return &Store{dir: dir}, nil
}

func (s *Store) path(name string) (string, error) {
	if name == "" || name != filepath.Base(name) || strings.HasPrefix(name, ".") {
		return "", fmt.Errorf("store: %q is not a plain file name", name)
	}
	return filepath.Join(s.dir, name), nil
}

// Load reads the JSON file name into v. A missing file returns an error that
// matches os.ErrNotExist.
func (s *Store) Load(name string, v any) error {
	p, err := s.path(name)
	if err != nil {
		return err
	}
	b, err := os.ReadFile(p)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, v)
}

// Save writes v as JSON to name: temporary file, fsync, mode 644, rename.
func (s *Store) Save(name string, v any) error {
	p, err := s.path(name)
	if err != nil {
		return err
	}
	b, err := json.MarshalIndent(v, "", " ")
	if err != nil {
		return err
	}
	b = append(b, '\n')
	s.mu.Lock()
	defer s.mu.Unlock()
	f, err := os.CreateTemp(s.dir, tmpPrefix+name+".*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	ok := false
	defer func() {
		if !ok {
			_ = os.Remove(tmp)
		}
	}()
	if _, err := f.Write(b); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmp, 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmp, p); err != nil {
		return err
	}
	ok = true
	return nil
}

// IsNotExist reports whether err means the file is not there yet.
func IsNotExist(err error) bool { return errors.Is(err, os.ErrNotExist) }
