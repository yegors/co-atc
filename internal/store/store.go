// Package store keeps all settings in one SQLite database.
//
// Settings are small JSON documents addressed by kind and id. Every change is
// also logged, so an earlier value can be looked up and restored.
package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"time"

	_ "modernc.org/sqlite"
)

var ErrNotFound = errors.New("not found")

const changesKept = 1000

type Store struct{ db *sql.DB }

func Open(path string) (*Store, error) {
	db, err := sql.Open("sqlite", path+"?_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)&_pragma=busy_timeout(5000)&_pragma=journal_size_limit(4194304)")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	_, err = db.Exec(`
		CREATE TABLE IF NOT EXISTS settings (
			kind TEXT NOT NULL, id TEXT NOT NULL, value TEXT NOT NULL,
			PRIMARY KEY (kind, id)) WITHOUT ROWID;
		CREATE TABLE IF NOT EXISTS setting_changes (
			seq INTEGER PRIMARY KEY, at INTEGER NOT NULL,
			kind TEXT NOT NULL, id TEXT NOT NULL, old TEXT, new TEXT);`)
	if err != nil {
		db.Close()
		return nil, fmt.Errorf("open settings %s: %w", path, err)
	}
	_ = os.Chmod(path, 0o600) // it holds API keys
	return &Store{db}, nil
}

func (s *Store) Close() error { return s.db.Close() }

// Get loads one document into v.
func (s *Store) Get(kind, id string, v any) error {
	var raw string
	err := s.db.QueryRow(`SELECT value FROM settings WHERE kind=? AND id=?`, kind, id).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	return json.Unmarshal([]byte(raw), v)
}

// Put saves one document. Saving an unchanged value writes nothing.
func (s *Store) Put(kind, id string, v any) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return s.change(kind, id, sql.NullString{String: string(raw), Valid: true})
}

// Delete removes one document.
func (s *Store) Delete(kind, id string) error { return s.change(kind, id, sql.NullString{}) }

func (s *Store) change(kind, id string, new sql.NullString) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var old sql.NullString
	if err := tx.QueryRow(`SELECT value FROM settings WHERE kind=? AND id=?`, kind, id).Scan(&old); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if old == new {
		return nil
	}
	if new.Valid {
		_, err = tx.Exec(`INSERT INTO settings VALUES(?,?,?) ON CONFLICT DO UPDATE SET value=excluded.value`, kind, id, new)
	} else {
		_, err = tx.Exec(`DELETE FROM settings WHERE kind=? AND id=?`, kind, id)
	}
	if err != nil {
		return err
	}
	if _, err = tx.Exec(`INSERT INTO setting_changes(at,kind,id,old,new) VALUES(?,?,?,?,?)`, time.Now().Unix(), kind, id, old, new); err != nil {
		return err
	}
	if _, err = tx.Exec(`DELETE FROM setting_changes WHERE seq <= (SELECT max(seq) FROM setting_changes) - ?`, changesKept); err != nil {
		return err
	}
	return tx.Commit()
}

// Each calls fn with every document of a kind, ordered by id.
func (s *Store) Each(kind string, fn func(id string, raw []byte) error) error {
	rows, err := s.db.Query(`SELECT id, value FROM settings WHERE kind=? ORDER BY id`, kind)
	if err != nil {
		return err
	}
	type doc struct {
		id  string
		raw []byte
	}
	var docs []doc
	for rows.Next() {
		var d doc
		if err := rows.Scan(&d.id, &d.raw); err != nil {
			rows.Close()
			return err
		}
		docs = append(docs, d)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, d := range docs {
		if err := fn(d.id, d.raw); err != nil {
			return fmt.Errorf("setting %s/%s: %w", kind, d.id, err)
		}
	}
	return nil
}
