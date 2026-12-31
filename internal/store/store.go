// Package store keeps everything the program knows in one SQLite file.
package store

import (
	"context"
	"database/sql"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/ncruces/go-sqlite3"
	"github.com/ncruces/go-sqlite3/driver"

	"github.com/Omniatek-fr/omnitalon/internal/fault"
)

const version = 2

//go:embed schema.sql
var schema string

// upgrades take a database from the version of their index to the next one. The first one is schema.
var upgrades = []string{1: "ALTER TABLE candidate ADD COLUMN spare INTEGER NOT NULL DEFAULT 0"}

type Store struct{ db *sql.DB }

// Open opens the database, and creates it the first time. A database written by a newer program is refused, untouched, with
// the fault "store.newer".
func Open(path string) (*Store, error) {
	db, err := driver.Open(path, func(c *sqlite3.Conn) error {
		return c.Exec("PRAGMA synchronous=FULL; PRAGMA foreign_keys=ON")
	})
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1) // one process and small requests: they wait for each other
	s := &Store{db}
	if err := s.prepare(); err != nil {
		db.Close()
		return nil, full(err)
	}
	return s, nil
}

// OpenCopy opens a copy of the database in folder, and leaves the one of a program that runs alone.
func OpenCopy(path, folder string) (*Store, error) {
	copied := filepath.Join(folder, filepath.Base(path))
	var err error
	for range 5 { // the program may write between the two files
		var before, after string
		before, err = stamp(path)
		for _, suffix := range []string{"", "-wal"} {
			if e := copyFile(path+suffix, copied+suffix); e != nil && !(suffix != "" && errors.Is(e, os.ErrNotExist)) {
				err = errors.Join(err, e)
			}
		}
		if err != nil {
			return nil, err
		}
		if after, err = stamp(path); err == nil && after == before {
			break
		}
	}
	if err != nil {
		return nil, err
	}
	return Open(copied)
}

func stamp(path string) (string, error) {
	info, err := os.Stat(path)
	if err != nil {
		return "", err
	}
	text := fmt.Sprint(info.Size(), info.ModTime().UnixNano())
	if info, err := os.Stat(path + "-wal"); err == nil {
		text += fmt.Sprint(" ", info.Size(), info.ModTime().UnixNano())
	}
	return text, nil
}

func copyFile(from, to string) error {
	in, err := os.Open(from)
	if errors.Is(err, os.ErrNotExist) {
		os.Remove(to) // of the try before
	}
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(to, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	return errors.Join(err, out.Close())
}

func (s *Store) prepare() error {
	return s.write(func(tx *sql.Tx) error {
		var found int
		if err := tx.QueryRow("PRAGMA user_version").Scan(&found); err != nil {
			return err
		}
		switch {
		case found > version:
			return fault.New("store.newer", nil, "found", found, "known", version)
		case found == version:
			return nil
		case found == 0:
			if _, err := tx.Exec(schema); err != nil {
				return err
			}
		default:
			for _, q := range upgrades[found:] {
				if _, err := tx.Exec(q); err != nil {
					return err
				}
			}
		}
		_, err := tx.Exec(fmt.Sprintf("PRAGMA user_version=%d", version))
		return err
	}, "PRAGMA journal_mode=WAL")
}

func (s *Store) Close() error { return s.db.Close() }

// write runs f in one transaction. after is run outside of it, once it is committed.
func (s *Store) write(f func(*sql.Tx) error, after ...string) error {
	tx, err := s.db.BeginTx(context.Background(), nil)
	if err != nil {
		return full(err)
	}
	defer tx.Rollback()
	if err := f(tx); err != nil {
		return full(err)
	}
	if err := tx.Commit(); err != nil {
		return full(err)
	}
	for _, q := range after {
		if _, err := s.db.Exec(q); err != nil {
			return full(err)
		}
	}
	return nil
}

func (s *Store) exec(query string, args ...any) error {
	return s.write(func(tx *sql.Tx) error { return exec(tx, query, args...) })
}

func exec(tx *sql.Tx, query string, args ...any) error {
	_, err := tx.Exec(query, args...)
	return err
}

// full gives its fault to a full disk.
func full(err error) error {
	if errors.Is(err, sqlite3.FULL) {
		return fault.New("disk.full", err)
	}
	return err
}

// Unusable tells whether the database can never be read by this version: damaged, not a database, or of a newer version. A
// full disk or a file in use is another matter.
func Unusable(err error) bool {
	var f *fault.Fault
	return errors.Is(err, sqlite3.CORRUPT) || errors.Is(err, sqlite3.NOTADB) || errors.As(err, &f) && f.Code == "store.newer"
}

func now() string { return time.Now().UTC().Format(time.RFC3339) }

// text is the JSON of v, or NULL for a nil pointer or a nil list.
func text(v any) (sql.NullString, error) {
	b, err := json.Marshal(v)
	if err != nil || string(b) == "null" {
		return sql.NullString{}, err
	}
	return sql.NullString{String: string(b), Valid: true}, nil
}

func read(s sql.NullString, v any) error {
	if !s.Valid {
		return nil
	}
	return json.Unmarshal([]byte(s.String), v)
}

// Setting reads the value kept under a key into v. found is false, and v is left alone, when there is none.
func (s *Store) Setting(key string, v any) (found bool, err error) {
	var value string
	err = s.db.QueryRow("SELECT value FROM setting WHERE key=?", key).Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, json.Unmarshal([]byte(value), v)
}

// SetSetting keeps the JSON of v under a key.
func (s *Store) SetSetting(key string, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return s.exec("INSERT INTO setting VALUES(?,?) ON CONFLICT DO UPDATE SET value=excluded.value", key, string(b))
}

// AllSettings gives every key with its JSON.
func (s *Store) AllSettings() ([][2]string, error) {
	rows, err := s.db.Query("SELECT key, value FROM setting ORDER BY key")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out [][2]string
	for rows.Next() {
		var kv [2]string
		if err := rows.Scan(&kv[0], &kv[1]); err != nil {
			return out, err
		}
		out = append(out, kv)
	}
	return out, rows.Err()
}

// File is a file that the program downloaded.
type File struct {
	Path, ModelID, SHA256 string
	Size                  int64
	AddedAt               string
}

func (s *Store) Files() ([]File, error) {
	rows, err := s.db.Query("SELECT path, model_id, sha256, size, added_at FROM file ORDER BY path")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []File
	for rows.Next() {
		var f File
		if err := rows.Scan(&f.Path, &f.ModelID, &f.SHA256, &f.Size, &f.AddedAt); err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

func addFile(tx *sql.Tx, f File) error {
	return exec(tx, `INSERT INTO file VALUES(?,?,?,?,?) ON CONFLICT DO UPDATE SET model_id=excluded.model_id,
		sha256=excluded.sha256, size=excluded.size`, f.Path, f.ModelID, f.SHA256, f.Size, now())
}

// AddFile records a downloaded file: the program may delete it later.
func (s *Store) AddFile(f File) error {
	return s.write(func(tx *sql.Tx) error { return addFile(tx, f) })
}

// RemoveFile forgets a file, once it is deleted.
func (s *Store) RemoveFile(path string) error { return s.exec("DELETE FROM file WHERE path=?", path) }
