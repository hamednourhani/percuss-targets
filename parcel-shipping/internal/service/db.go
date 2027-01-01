package service

import (
	"context"
	"database/sql"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
	"time"

	_ "modernc.org/sqlite"
)

const (
	defaultMaxOpenConns = 10
	seedShipmentCount   = 200
)

// Store manages the SQLite database lifecycle and fast seed-copy resets.
type Store struct {
	mu       sync.RWMutex
	seedPath string
	livePath string
	db       *sql.DB
	epochCtx context.Context
	cancelFn context.CancelFunc
}

type seedDepot struct {
	ID            string
	Name          string
	City          string
	Zone          string
	DailyCapacity int
}

var seededDepots = []seedDepot{
	{ID: "dep-ber-01", Name: "Berlin Nord Hub", City: "Berlin", Zone: "DE-BE", DailyCapacity: 500},
	{ID: "dep-mun-01", Name: "Munich South Hub", City: "Munich", Zone: "DE-BY", DailyCapacity: 450},
	{ID: "dep-ham-01", Name: "Hamburg Port Hub", City: "Hamburg", Zone: "DE-HH", DailyCapacity: 400},
	{ID: "dep-fra-01", Name: "Frankfurt Central Hub", City: "Frankfurt", Zone: "DE-HE", DailyCapacity: 600},
	{ID: "dep-col-01", Name: "Cologne West Hub", City: "Cologne", Zone: "DE-NW", DailyCapacity: 420},
	{ID: "dep-stu-01", Name: "Stuttgart Hub", City: "Stuttgart", Zone: "DE-BW", DailyCapacity: 350},
	{ID: "dep-dus-01", Name: "Dusseldorf Hub", City: "Dusseldorf", Zone: "DE-NW", DailyCapacity: 380},
	{ID: "dep-lei-01", Name: "Leipzig Air Hub", City: "Leipzig", Zone: "DE-SN", DailyCapacity: 520},
}

var validZones = map[string]bool{
	"DE-BE": true, "DE-BY": true, "DE-HH": true, "DE-HE": true,
	"DE-NW": true, "DE-BW": true, "DE-SN": true, "DE-NI": true,
	"EU-FR": true, "EU-NL": true, "EU-AT": true, "EU-PL": true,
}

var validStatuses = map[string]bool{
	"created":    true,
	"in_transit": true,
	"delivered":  true,
	"cancelled":  true,
}

var validEventTypes = map[string]bool{
	"label_created":    true,
	"picked_up":        true,
	"arrived_at_depot": true,
	"departed_depot":   true,
	"out_for_delivery": true,
	"delivered":        true,
	"exception":        true,
}

var validServiceLevels = map[string]bool{
	"standard": true,
	"express":  true,
	"economy":  true,
}

// NewStore builds a deterministic seed SQLite file (once) and copies it to livePath.
func NewStore(dataDir string) (*Store, error) {
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return nil, fmt.Errorf("create data dir: %w", err)
	}
	seedPath := filepath.Join(dataDir, "seed.db")
	livePath := filepath.Join(dataDir, "live.db")

	_ = os.Remove(seedPath)
	_ = os.Remove(seedPath + "-wal")
	_ = os.Remove(seedPath + "-shm")

	if err := buildSeedDB(seedPath); err != nil {
		return nil, fmt.Errorf("build seed db: %w", err)
	}
	if err := copySeedToLive(seedPath, livePath); err != nil {
		return nil, fmt.Errorf("copy seed db: %w", err)
	}

	db, err := openLiveDB(livePath)
	if err != nil {
		return nil, fmt.Errorf("open live db: %w", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	return &Store{
		seedPath: seedPath,
		livePath: livePath,
		db:       db,
		epochCtx: ctx,
		cancelFn: cancel,
	}, nil
}

// Acquire returns the current DB handle and epoch context.
// Callers must hold release() only briefly or rely on epochCtx cancellation on Reset.
func (s *Store) Acquire(parent context.Context) (*sql.DB, context.Context, context.CancelFunc) {
	s.mu.RLock()
	db := s.db
	epoch := s.epochCtx
	s.mu.RUnlock()

	ctx, cancel := context.WithCancel(parent)
	stop := context.AfterFunc(epoch, cancel)
	return db, ctx, func() {
		stop()
		cancel()
	}
}

// BaseContext returns the current epoch context, cancelled on Reset.
func (s *Store) BaseContext() context.Context {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.epochCtx
}

// Ping checks connectivity to the active database.
func (s *Store) Ping(ctx context.Context) error {
	s.mu.RLock()
	db := s.db
	s.mu.RUnlock()
	if db == nil {
		return fmt.Errorf("database closed")
	}
	return db.PingContext(ctx)
}

// Reset cancels in-flight epoch contexts, replaces live.db with seed.db, and reopens SQLite.
func (s *Store) Reset() error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.cancelFn != nil {
		s.cancelFn()
	}
	if s.db != nil {
		_ = s.db.Close()
		s.db = nil
	}

	if err := copySeedToLive(s.seedPath, s.livePath); err != nil {
		return fmt.Errorf("restore seed db: %w", err)
	}

	db, err := openLiveDB(s.livePath)
	if err != nil {
		return fmt.Errorf("reopen live db: %w", err)
	}
	s.db = db
	s.epochCtx, s.cancelFn = context.WithCancel(context.Background())
	return nil
}

// Close closes the active database handle.
func (s *Store) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cancelFn != nil {
		s.cancelFn()
	}
	if s.db != nil {
		err := s.db.Close()
		s.db = nil
		return err
	}
	return nil
}

func openLiveDB(path string) (*sql.DB, error) {
	dsn := fmt.Sprintf("file:%s?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=foreign_keys(1)", path)
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(defaultMaxOpenConns)
	db.SetMaxIdleConns(defaultMaxOpenConns)
	if err := db.Ping(); err != nil {
		_ = db.Close()
		return nil, err
	}
	return db, nil
}

func copySeedToLive(seedPath, livePath string) error {
	_ = os.Remove(livePath)
	_ = os.Remove(livePath + "-wal")
	_ = os.Remove(livePath + "-shm")

	src, err := os.Open(seedPath)
	if err != nil {
		return err
	}
	defer src.Close()

	dst, err := os.OpenFile(livePath, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	if _, err := io.Copy(dst, src); err != nil {
		_ = dst.Close()
		return err
	}
	return dst.Close()
}

func buildSeedDB(path string) error {
	dsn := fmt.Sprintf("file:%s?_pragma=busy_timeout(5000)&_pragma=journal_mode(DELETE)&_pragma=foreign_keys(1)", path)
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return err
	}
	defer db.Close()

	schema := `
CREATE TABLE depots (
	id TEXT PRIMARY KEY,
	name TEXT NOT NULL,
	city TEXT NOT NULL,
	zone TEXT NOT NULL,
	daily_capacity INTEGER NOT NULL
);

CREATE TABLE shipments (
	id TEXT PRIMARY KEY,
	depot_id TEXT NOT NULL REFERENCES depots(id),
	destination_zone TEXT NOT NULL,
	service_level TEXT NOT NULL,
	status TEXT NOT NULL,
	total_weight_kg REAL NOT NULL,
	parcel_count INTEGER NOT NULL,
	instructions TEXT NOT NULL DEFAULT '',
	created_at TEXT NOT NULL
);
CREATE INDEX idx_shipments_depot_status ON shipments(depot_id, status);
CREATE INDEX idx_shipments_created_at ON shipments(created_at DESC);
CREATE INDEX idx_shipments_status ON shipments(status);

CREATE TABLE shipment_parcels (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	shipment_id TEXT NOT NULL REFERENCES shipments(id) ON DELETE CASCADE,
	weight_kg REAL NOT NULL,
	length_cm INTEGER NOT NULL,
	width_cm INTEGER NOT NULL,
	height_cm INTEGER NOT NULL,
	description TEXT NOT NULL DEFAULT ''
);
CREATE INDEX idx_parcels_shipment_id ON shipment_parcels(shipment_id);

CREATE TABLE shipment_events (
	id TEXT PRIMARY KEY,
	shipment_id TEXT NOT NULL REFERENCES shipments(id) ON DELETE CASCADE,
	event_type TEXT NOT NULL,
	depot_id TEXT NOT NULL REFERENCES depots(id),
	note TEXT NOT NULL DEFAULT '',
	created_at TEXT NOT NULL
);
CREATE INDEX idx_events_shipment_created ON shipment_events(shipment_id, created_at ASC);

CREATE TABLE pickups (
	id TEXT PRIMARY KEY,
	depot_id TEXT NOT NULL REFERENCES depots(id),
	pickup_date TEXT NOT NULL,
	window_start TEXT NOT NULL,
	window_end TEXT NOT NULL,
	shipment_count INTEGER NOT NULL,
	note TEXT NOT NULL DEFAULT '',
	status TEXT NOT NULL,
	created_at TEXT NOT NULL
);
CREATE INDEX idx_pickups_depot_date ON pickups(depot_id, pickup_date);

CREATE TABLE transfers (
	id TEXT PRIMARY KEY,
	from_depot_id TEXT NOT NULL REFERENCES depots(id),
	to_depot_id TEXT NOT NULL REFERENCES depots(id),
	shipment_count INTEGER NOT NULL,
	note TEXT NOT NULL DEFAULT '',
	status TEXT NOT NULL,
	created_at TEXT NOT NULL
);
CREATE INDEX idx_transfers_depots ON transfers(from_depot_id, to_depot_id);

CREATE TABLE manifests (
	id TEXT PRIMARY KEY,
	depot_id TEXT NOT NULL REFERENCES depots(id),
	manifest_date TEXT NOT NULL,
	batch_code TEXT NOT NULL,
	shipment_count INTEGER NOT NULL,
	total_weight_kg REAL NOT NULL,
	digest TEXT NOT NULL,
	created_at TEXT NOT NULL
);
CREATE INDEX idx_manifests_depot_date ON manifests(depot_id, manifest_date);
`
	if _, err := db.Exec(schema); err != nil {
		return fmt.Errorf("create schema: %w", err)
	}

	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	for _, d := range seededDepots {
		if _, err := tx.Exec(
			`INSERT INTO depots (id, name, city, zone, daily_capacity) VALUES (?, ?, ?, ?, ?)`,
			d.ID, d.Name, d.City, d.Zone, d.DailyCapacity,
		); err != nil {
			return err
		}
	}

	baseTime := time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC)
	zones := []string{"DE-BE", "DE-BY", "DE-HH", "DE-HE", "DE-NW", "DE-BW", "EU-FR", "EU-NL"}
	levels := []string{"standard", "express", "economy"}
	statuses := []string{"created", "in_transit", "delivered", "created"}
	eventTypes := []string{"label_created", "picked_up", "arrived_at_depot", "departed_depot"}

	for i := 1; i <= seedShipmentCount; i++ {
		sid := fmt.Sprintf("shp-%04d", i)
		depot := seededDepots[(i-1)%len(seededDepots)]
		zone := zones[(i-1)%len(zones)]
		level := levels[(i-1)%len(levels)]
		status := statuses[(i-1)%len(statuses)]
		created := baseTime.Add(time.Duration(i*37) * time.Minute)

		parcelCount := 2 + (i % 3) // 2..4 parcels
		totalWeight := 0.0
		type parcelRow struct {
			w          float64
			l, wd, h   int
			desc       string
		}
		parcels := make([]parcelRow, 0, parcelCount)
		for p := 0; p < parcelCount; p++ {
			w := float64(1+((i+p)%12)) + 0.5
			totalWeight += w
			parcels = append(parcels, parcelRow{
				w:    w,
				l:    20 + ((i + p) % 40),
				wd:   15 + ((i + p) % 30),
				h:    10 + ((i + p) % 25),
				desc: fmt.Sprintf("Parcel %d", p+1),
			})
		}

		if _, err := tx.Exec(
			`INSERT INTO shipments (id, depot_id, destination_zone, service_level, status, total_weight_kg, parcel_count, instructions, created_at)
			 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			sid, depot.ID, zone, level, status, totalWeight, parcelCount, "Leave at reception", created.Format(time.RFC3339),
		); err != nil {
			return err
		}

		for _, pr := range parcels {
			if _, err := tx.Exec(
				`INSERT INTO shipment_parcels (shipment_id, weight_kg, length_cm, width_cm, height_cm, description)
				 VALUES (?, ?, ?, ?, ?, ?)`,
				sid, pr.w, pr.l, pr.wd, pr.h, pr.desc,
			); err != nil {
				return err
			}
		}

		eventCount := 3 + (i % 2) // 3..4 events
		for e := 0; e < eventCount; e++ {
			eid := fmt.Sprintf("evt-%04d-%02d", i, e+1)
			etype := eventTypes[e%len(eventTypes)]
			evTime := created.Add(time.Duration(e*90) * time.Minute)
			if _, err := tx.Exec(
				`INSERT INTO shipment_events (id, shipment_id, event_type, depot_id, note, created_at)
				 VALUES (?, ?, ?, ?, ?, ?)`,
				eid, sid, etype, depot.ID, "Scan recorded", evTime.Format(time.RFC3339),
			); err != nil {
				return err
			}
		}
	}

	for i, d := range seededDepots {
		for j := 0; j < 2; j++ {
			pid := fmt.Sprintf("pku-%02d-%02d", i+1, j+1)
			day := baseTime.AddDate(0, 0, i+j).Format("2006-01-02")
			created := baseTime.Add(time.Duration((i*2+j)*60) * time.Minute)
			if _, err := tx.Exec(
				`INSERT INTO pickups (id, depot_id, pickup_date, window_start, window_end, shipment_count, note, status, created_at)
				 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
				pid, d.ID, day, "09:00", "12:00", 5+j, "Standard dock pickup", "scheduled", created.Format(time.RFC3339),
			); err != nil {
				return err
			}
		}
	}

	return tx.Commit()
}
