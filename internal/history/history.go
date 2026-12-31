// Package history stores what happened: aircraft tracks, events and radio
// transmissions. Rows are collected in memory and written together, which
// keeps disk traffic low; a crash loses at most one interval.
package history

import (
	"context"
	"database/sql"
	"encoding/json"
	"log/slog"
	"math"
	"sync"
	"time"

	_ "modernc.org/sqlite"

	"github.com/yegors/co-atc/internal/traffic"
)

const (
	every = 10 * time.Second
	keep  = 7 * 24 * time.Hour
)

// Event is something worth telling: a landing, an emergency code.
type Event struct {
	ID       int64     `json:"id"`
	At       time.Time `json:"at"`
	Kind     string    `json:"kind"`
	Hex      string    `json:"hex,omitempty"`
	Callsign string    `json:"callsign,omitempty"`
	Runway   string    `json:"runway,omitempty"`
	Text     string    `json:"text"`
	Inferred bool      `json:"inferred,omitempty"` // concluded, not observed
}

// Transmission is one time somebody spoke on a frequency.
type Transmission struct {
	ID       int64     `json:"id"`
	At       time.Time `json:"at"`
	Seconds  float64   `json:"seconds"`
	Receiver int       `json:"receiver"`
	Name     string    `json:"name"`
	Group    string    `json:"group"`
	Freq     uint64    `json:"freq"`
	Signal   float64   `json:"signal"`          // dB above noise
	Offset   float64   `json:"offset"`          // hertz the carrier was off the channel (AM)
	Shape    []byte    `json:"shape,omitempty"` // loudness of every tenth of a second, 0-255
	Text     string    `json:"text,omitempty"`
	State    string    `json:"state,omitempty"`    // pending, failed; empty when settled
	Aircraft []string  `json:"aircraft,omitempty"` // named in the text
	TX       int       `json:"tx,omitempty"`       // transmitters on a channel, told apart by their offset
	Role     string    `json:"role,omitempty"`     // atc or aircraft, once it is known
	From     string    `json:"from,omitempty"`     // the aircraft that spoke
	FromName string    `json:"from_name,omitempty"`
	To       string    `json:"to,omitempty"` // the aircraft that was spoken to
	ToName   string    `json:"to_name,omitempty"`
	How      string    `json:"how,omitempty"`   // said, number, carrier or order: how From or To is known
	Radio    string    `json:"radio,omitempty"` // that received it
	Same     int64     `json:"same,omitempty"`  // the transmission on another channel that brought the same words
	Audio    bool      `json:"audio"`           // still in memory for replay
}

// Flight is one visit of an aircraft.
type Flight struct {
	Hex      string    `json:"hex"`
	Callsign string    `json:"callsign,omitempty"`
	Reg      string    `json:"reg,omitempty"`
	Type     string    `json:"type,omitempty"`
	First    time.Time `json:"first"`
	Last     time.Time `json:"last"`
}

type pointRow struct {
	addr uint32
	p    traffic.Point
}

type Store struct {
	db  *sql.DB
	log *slog.Logger

	mu     sync.Mutex
	points []pointRow
	rows   []func(*sql.Tx) error
	nextID int64
	fault  bool
}

func Open(path string, log *slog.Logger) (*Store, error) {
	db, err := sql.Open("sqlite", path+"?_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)&_pragma=busy_timeout(5000)&_pragma=journal_size_limit(16777216)")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(4)
	// Points are ordered by time: new rows go to the end of the table, so few
	// pages are rewritten, and replaying or deleting a period reads one run.
	_, err = db.Exec(`
		CREATE TABLE IF NOT EXISTS points (at INTEGER, addr INTEGER, lat INTEGER, lon INTEGER, alt INTEGER, gs INTEGER, track INTEGER, PRIMARY KEY (at, addr)) WITHOUT ROWID;
		CREATE TABLE IF NOT EXISTS flights (first INTEGER, addr INTEGER, last INTEGER, callsign TEXT, reg TEXT, type TEXT, PRIMARY KEY (first, addr)) WITHOUT ROWID;
		CREATE TABLE IF NOT EXISTS events (id INTEGER PRIMARY KEY, at INTEGER, doc TEXT);
		CREATE TABLE IF NOT EXISTS transmissions (id INTEGER PRIMARY KEY, at INTEGER, doc TEXT);
		CREATE TABLE IF NOT EXISTS datalink (id INTEGER PRIMARY KEY, at INTEGER, doc TEXT);`)
	if err != nil {
		db.Close()
		return nil, err
	}
	// Ids are times, so they keep rising across restarts without a query.
	return &Store{db: db, log: log, nextID: time.Now().UnixMilli()}, nil
}

// NextID returns a unique, rising number.
func (s *Store) NextID() int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.nextID = max(s.nextID+1, time.Now().UnixMilli())
	return s.nextID
}

func (s *Store) AddPoint(addr uint32, p traffic.Point) {
	s.mu.Lock()
	if len(s.points) < 200000 { // bounded if the disk stops working
		s.points = append(s.points, pointRow{addr, p})
	}
	s.mu.Unlock()
}

func (s *Store) add(fn func(*sql.Tx) error) {
	s.mu.Lock()
	if len(s.rows) < 50000 {
		s.rows = append(s.rows, fn)
	}
	s.mu.Unlock()
}

func (s *Store) AddEvent(e Event) {
	s.add(func(tx *sql.Tx) error {
		b, _ := json.Marshal(e)
		_, err := tx.Exec(`INSERT OR REPLACE INTO events VALUES(?,?,?)`, e.ID, e.At.UnixMilli(), string(b))
		return err
	})
}

func (s *Store) AddTransmission(t Transmission) {
	s.add(func(tx *sql.Tx) error {
		b, _ := json.Marshal(t)
		_, err := tx.Exec(`INSERT OR REPLACE INTO transmissions VALUES(?,?,?)`, t.ID, t.At.UnixMilli(), string(b))
		return err
	})
}

func (s *Store) AddFlight(a traffic.Aircraft) {
	addr, _ := traffic.ParseHex(a.Hex)
	s.add(func(tx *sql.Tx) error {
		_, err := tx.Exec(`INSERT OR REPLACE INTO flights VALUES(?,?,?,?,?,?)`, a.First.UnixMilli(), addr, a.Seen.UnixMilli(), a.Callsign, a.Reg, a.Type)
		return err
	})
}

// Run writes periodically until ctx ends.
func (s *Store) Run(ctx context.Context) {
	tick := time.NewTicker(every)
	defer tick.Stop()
	clean := time.NewTicker(time.Hour)
	defer clean.Stop()
	s.expire()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			s.Flush()
		case <-clean.C:
			s.expire()
		}
	}
}

func scaled(v *float64, k float64) any {
	if v == nil {
		return nil
	}
	return int64(math.Round(*v * k))
}

// Flush writes everything collected so far. After a failure the rows are kept
// for the next attempt.
func (s *Store) Flush() {
	s.mu.Lock()
	points, rows := s.points, s.rows
	s.points, s.rows = nil, nil
	s.mu.Unlock()
	if len(points)+len(rows) == 0 {
		return
	}
	err := s.write(points, rows)
	s.mu.Lock()
	defer s.mu.Unlock()
	if err != nil {
		s.points, s.rows = append(points, s.points...), append(rows, s.rows...)
		if !s.fault {
			s.log.Error("history is not being saved", "error", err)
		}
	} else if s.fault {
		s.log.Info("history is being saved again")
	}
	s.fault = err != nil
}

func (s *Store) write(points []pointRow, rows []func(*sql.Tx) error) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	st, err := tx.Prepare(`INSERT OR IGNORE INTO points VALUES(?,?,?,?,?,?,?)`)
	if err != nil {
		return err
	}
	defer st.Close()
	for _, r := range points {
		var alt any
		if r.p.Alt != nil {
			alt = *r.p.Alt
		}
		if _, err := st.Exec(r.p.At.UnixMilli(), r.addr, scaled(&r.p.Lat, 1e5), scaled(&r.p.Lon, 1e5), alt, scaled(r.p.GS, 1), scaled(r.p.Track, 1)); err != nil {
			return err
		}
	}
	for _, fn := range rows {
		if err := fn(tx); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) expire() {
	old := time.Now().Add(-keep).UnixMilli()
	for _, q := range []string{
		`DELETE FROM points WHERE at < ?`, `DELETE FROM flights WHERE first < ?`,
		`DELETE FROM events WHERE id < ?`, `DELETE FROM transmissions WHERE id < ?`, `DELETE FROM datalink WHERE id < ?`} {
		if _, err := s.db.Exec(q, old); err != nil {
			s.log.Error("deleting old history", "error", err)
		}
	}
}

func (s *Store) Close() error {
	s.Flush()
	return s.db.Close()
}

// Track returns stored points of one aircraft, or of all if addr is 0.
func (s *Store) Track(addr uint32, from, to time.Time) (map[uint32][]traffic.Point, error) {
	s.Flush()
	q, args := `SELECT at, addr, lat, lon, alt, gs, track FROM points WHERE at BETWEEN ? AND ?`, []any{from.UnixMilli(), to.UnixMilli()}
	if addr != 0 {
		q, args = q+` AND addr = ?`, append(args, addr)
	}
	rows, err := s.db.Query(q+` ORDER BY at`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[uint32][]traffic.Point{}
	for rows.Next() {
		var at, lat, lon int64
		var who uint32
		var alt, gs, trk sql.NullInt64
		if err := rows.Scan(&at, &who, &lat, &lon, &alt, &gs, &trk); err != nil {
			return nil, err
		}
		p := traffic.Point{At: time.UnixMilli(at), Lat: float64(lat) / 1e5, Lon: float64(lon) / 1e5}
		if alt.Valid {
			v := int(alt.Int64)
			p.Alt = &v
		}
		if gs.Valid {
			v := float64(gs.Int64)
			p.GS = &v
		}
		if trk.Valid {
			v := float64(trk.Int64)
			p.Track = &v
		}
		out[who] = append(out[who], p)
	}
	return out, rows.Err()
}

func docs[T any](s *Store, table string, before int64, limit int, search string) ([]T, error) {
	s.Flush()
	if before <= 0 {
		before = math.MaxInt64
	}
	limit = max(1, min(limit, 1000))
	rows, err := s.db.Query(`SELECT doc FROM `+table+` WHERE id < ? AND (? = '' OR instr(lower(doc), lower(?)) > 0) ORDER BY id DESC LIMIT ?`, before, search, search, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []T{}
	for rows.Next() {
		var raw string
		var v T
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(raw), &v); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// Events returns the newest events first.
func (s *Store) Events(before int64, limit int, search string) ([]Event, error) {
	return docs[Event](s, "events", before, limit, search)
}

// Transmissions returns the newest transmissions first.
func (s *Store) Transmissions(before int64, limit int, search string) ([]Transmission, error) {
	return docs[Transmission](s, "transmissions", before, limit, search)
}

// AddDatalink stores a text message under its number.
func (s *Store) AddDatalink(id int64, at time.Time, v any) {
	b, err := json.Marshal(v)
	if err != nil {
		return
	}
	s.add(func(tx *sql.Tx) error {
		_, err := tx.Exec(`INSERT OR REPLACE INTO datalink VALUES(?,?,?)`, id, at.UnixMilli(), string(b))
		return err
	})
}

// Datalink returns the newest text messages first.
func Datalink[T any](s *Store, before int64, limit int, search string) ([]T, error) {
	return docs[T](s, "datalink", before, limit, search)
}

// Flights returns recent visits, newest first.
func (s *Store) Flights(search string, limit int) ([]Flight, error) {
	s.Flush()
	rows, err := s.db.Query(`SELECT first, addr, last, callsign, reg, type FROM flights
		WHERE ? = '' OR instr(lower(callsign||' '||reg||' '||type||' '||printf('%06x',addr)), lower(?)) > 0
		ORDER BY first DESC LIMIT ?`, search, search, max(1, min(limit, 1000)))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Flight{}
	for rows.Next() {
		var f Flight
		var first, last int64
		var addr uint32
		if err := rows.Scan(&first, &addr, &last, &f.Callsign, &f.Reg, &f.Type); err != nil {
			return nil, err
		}
		f.Hex, f.First, f.Last = traffic.Hex(addr), time.UnixMilli(first), time.UnixMilli(last)
		out = append(out, f)
	}
	return out, rows.Err()
}
