// Package webstorage keeps the renderer's localStorage for the native shells.
//
// index.ts kept its preferences in window.localStorage: the theme, the
// accent, the region style, the device's own name, the regions recently
// picked, the collapsed sections, the dismissed update and the rotation
// history. Chromium stored them in a LevelDB under userData. The native app
// keeps the same keys in a JSON file beside it, and on first start reads
// whatever the Electron app left in its LevelDB so nobody's choices are lost
// on the upgrade.
package webstorage

import (
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"unicode/utf16"

	"github.com/syndtr/goleveldb/leveldb"
	"github.com/syndtr/goleveldb/leveldb/opt"
	"github.com/syndtr/goleveldb/leveldb/util"
)

// FileName is the JSON file the native app keeps localStorage in, under userData.
const FileName = "local-storage.json"

// ElectronOrigin is the origin index.html was served from: main.ts loaded it
// with loadFile, and Chromium keys file:// pages under "file://".
const ElectronOrigin = "file://"

// Store is a localStorage persisted to a JSON file. Writes go to disk at
// once (localStorage is synchronous and the values are small).
type Store struct {
	path string
	mu   sync.Mutex
	data map[string]string
}

// Open loads userData's local-storage.json. When it does not exist yet, the
// values come from the Electron app's LevelDB under the same userData, and
// are written out so the migration happens once. A LevelDB that cannot be
// read leaves the store empty and is tried again next start.
func Open(userData string) (*Store, error) {
	s := &Store{path: filepath.Join(userData, FileName), data: map[string]string{}}
	raw, err := os.ReadFile(s.path)
	switch {
	case err == nil:
		if err := json.Unmarshal(raw, &s.data); err != nil {
			// A damaged file costs the preferences, as a cleared
			// localStorage would have; start over rather than fail.
			s.data = map[string]string{}
		}
		return s, nil
	case !errors.Is(err, fs.ErrNotExist):
		return s, err
	}
	migrated, err := ReadElectron(filepath.Join(userData, "Local Storage", "leveldb"), ElectronOrigin)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			// Never had the Electron app: nothing to bring over.
			return s, s.save()
		}
		return s, nil
	}
	s.data = migrated
	return s, s.save()
}

// Snapshot is every key and value.
func (s *Store) Snapshot() map[string]string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make(map[string]string, len(s.data))
	for k, v := range s.data {
		out[k] = v
	}
	return out
}

// Set stores a value, or removes the key when value is nil.
func (s *Store) Set(key string, value *string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if value == nil {
		if _, ok := s.data[key]; !ok {
			return nil
		}
		delete(s.data, key)
	} else {
		if cur, ok := s.data[key]; ok && cur == *value {
			return nil
		}
		s.data[key] = *value
	}
	return s.saveLocked()
}

func (s *Store) save() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.saveLocked()
}

func (s *Store) saveLocked() error {
	raw, err := json.Marshal(s.data)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(s.path), FileName+".tmp-*")
	if err != nil {
		return err
	}
	if _, err := tmp.Write(raw); err != nil {
		tmp.Close()
		os.Remove(tmp.Name())
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	if err := os.Rename(tmp.Name(), s.path); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	return nil
}

// ReadElectron reads one origin's localStorage out of Chromium's LevelDB at
// dir. It works on a copy, so the Electron app's files are never written
// (opening a LevelDB replays and compacts its log) and a running Electron
// app's lock does not stand in the way.
//
// Chromium's layout: "_<origin>\x00<key>" maps to the value, where key and
// value each start with a format byte, 0 for UTF-16LE and 1 for Latin-1.
func ReadElectron(dir, origin string) (map[string]string, error) {
	if _, err := os.Stat(filepath.Join(dir, "CURRENT")); err != nil {
		return nil, err
	}
	tmp, err := os.MkdirTemp("", "pangea-localstorage-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmp)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	for _, e := range entries {
		if e.IsDir() || e.Name() == "LOCK" {
			continue
		}
		if err := copyFile(filepath.Join(dir, e.Name()), filepath.Join(tmp, e.Name())); err != nil {
			return nil, err
		}
	}
	db, err := leveldb.OpenFile(tmp, &opt.Options{ErrorIfMissing: true})
	if err != nil {
		return nil, err
	}
	defer db.Close()
	prefix := []byte("_" + origin + "\x00")
	it := db.NewIterator(util.BytesPrefix(prefix), nil)
	defer it.Release()
	out := map[string]string{}
	for it.Next() {
		k, okK := decodeString(it.Key()[len(prefix):])
		v, okV := decodeString(it.Value())
		if okK && okV {
			out[k] = v
		}
	}
	return out, it.Error()
}

func decodeString(b []byte) (string, bool) {
	if len(b) == 0 {
		return "", false
	}
	switch b[0] {
	case 0:
		b = b[1:]
		if len(b)%2 != 0 {
			return "", false
		}
		u := make([]uint16, len(b)/2)
		for i := range u {
			u[i] = uint16(b[2*i]) | uint16(b[2*i+1])<<8
		}
		return string(utf16.Decode(u)), true
	case 1:
		var sb strings.Builder
		for _, c := range b[1:] {
			sb.WriteRune(rune(c))
		}
		return sb.String(), true
	}
	return "", false
}

func copyFile(from, to string) error {
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.Create(to)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}
