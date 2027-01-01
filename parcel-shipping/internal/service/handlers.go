package service

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"regexp"
	"runtime/debug"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

//go:embed openapi.json
var openAPISpec []byte

const maxBodyBytes = 5 << 20 // 5 MB

var timeHHMM = regexp.MustCompile(`^([01][0-9]|2[0-3]):[0-5][0-9]$`)

// Service serves the Parcel Shipping API and admin reset endpoints.
type Service struct {
	store           *Store
	faults          *FaultConfig
	writeMu         sync.Mutex
	depotLockMu     sync.Mutex
	depotLocks      map[string]chan struct{}
	manifestMu      sync.Mutex
	manifestCacheMu sync.Mutex
	manifestCache   map[string][]byte
	lastStat        atomic.Int64
}

// NewService constructs a clean Parcel Shipping API service.
func NewService(store *Store, faults *FaultConfig) *Service {
	if faults == nil {
		faults = ParseFaults("none")
	}
	return &Service{
		store:         store,
		faults:        faults,
		depotLocks:    make(map[string]chan struct{}),
		manifestCache: make(map[string][]byte),
	}
}

// APIHandler returns the HTTP handler for the public API port (:8080).
func (s *Service) APIHandler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /openapi.json", s.handleOpenAPI)
	mux.HandleFunc("POST /shipments", s.handleCreateShipment)
	mux.HandleFunc("GET /shipments", s.handleListShipments)
	mux.HandleFunc("GET /shipments/{id}", s.handleGetShipment)
	mux.HandleFunc("POST /shipments/{id}/cancel", s.handleCancelShipment)
	mux.HandleFunc("POST /shipments/{id}/events", s.handleCreateEvent)
	mux.HandleFunc("GET /shipments/{id}/events", s.handleListEvents)
	mux.HandleFunc("POST /quotes", s.handleCreateQuote)
	mux.HandleFunc("POST /pickups", s.handleCreatePickup)
	mux.HandleFunc("POST /transfers", s.handleCreateTransfer)
	mux.HandleFunc("POST /manifests", s.handleCreateManifest)
	mux.HandleFunc("GET /depots", s.handleListDepots)
	mux.HandleFunc("GET /reports/daily", s.handleDailyReport)
	return recoverMiddleware(mux)
}

// AdminHandler returns the HTTP handler for the local reset/health port (:8081).
func (s *Service) AdminHandler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /reset", s.handleReset)
	mux.HandleFunc("GET /health", s.handleHealth)
	return recoverMiddleware(mux)
}

func recoverMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if rec := recover(); rec != nil {
				writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal server error"})
			}
		}()
		next.ServeHTTP(w, r)
	})
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

func decodeJSON(w http.ResponseWriter, r *http.Request, dst any) error {
	r.Body = http.MaxBytesReader(w, r.Body, maxBodyBytes)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return err
	}
	if err := dec.Decode(&struct{}{}); err != io.EOF {
		return errors.New("unexpected trailing data")
	}
	return nil
}

func handleDecodeErr(w http.ResponseWriter, err error) {
	var maxErr *http.MaxBytesError
	if errors.As(err, &maxErr) {
		writeError(w, http.StatusRequestEntityTooLarge, "request body too large")
		return
	}
	writeError(w, http.StatusBadRequest, "invalid JSON request body")
}

func newID(prefix string) string {
	var b [6]byte
	_, _ = rand.Read(b[:])
	return fmt.Sprintf("%s-%s", prefix, hex.EncodeToString(b[:]))
}

func round2(v float64) float64 {
	return math.Round(v*100) / 100
}

func (s *Service) handleOpenAPI(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(openAPISpec)
}

func (s *Service) handleReset(w http.ResponseWriter, _ *http.Request) {
	start := time.Now()
	if err := s.store.Reset(); err != nil {
		writeError(w, http.StatusInternalServerError, "failed to reset state")
		return
	}
	s.manifestCacheMu.Lock()
	s.manifestCache = make(map[string][]byte)
	s.manifestCacheMu.Unlock()
	s.depotLockMu.Lock()
	s.depotLocks = make(map[string]chan struct{})
	s.depotLockMu.Unlock()
	s.lastStat.Store(0)
	debug.FreeOSMemory()
	writeJSON(w, http.StatusOK, map[string]any{
		"status":     "ok",
		"elapsed_ms": time.Since(start).Milliseconds(),
	})
}

func (s *Service) handleHealth(w http.ResponseWriter, r *http.Request) {
	if err := s.store.Ping(r.Context()); err != nil {
		writeError(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

type parcelInput struct {
	WeightKg    float64 `json:"weight_kg"`
	LengthCm    int     `json:"length_cm"`
	WidthCm     int     `json:"width_cm"`
	HeightCm    int     `json:"height_cm"`
	Description string  `json:"description"`
}

func validateParcels(parcels []parcelInput, maxItems int) error {
	if len(parcels) < 1 || (maxItems > 0 && len(parcels) > maxItems) {
		if maxItems > 0 {
			return fmt.Errorf("parcels must contain between 1 and %d items", maxItems)
		}
		return errors.New("parcels must contain at least 1 item")
	}
	for i, p := range parcels {
		if math.IsNaN(p.WeightKg) || math.IsInf(p.WeightKg, 0) || p.WeightKg < 0.1 || p.WeightKg > 500 {
			return fmt.Errorf("parcels[%d].weight_kg must be between 0.1 and 500", i)
		}
		if p.LengthCm < 1 || p.LengthCm > 300 || p.WidthCm < 1 || p.WidthCm > 200 || p.HeightCm < 1 || p.HeightCm > 200 {
			return fmt.Errorf("parcels[%d] dimensions out of range", i)
		}
		if len(p.Description) > 120 {
			return fmt.Errorf("parcels[%d].description exceeds 120 characters", i)
		}
	}
	return nil
}

type createShipmentReq struct {
	DepotID         string        `json:"depot_id"`
	DestinationZone string        `json:"destination_zone"`
	ServiceLevel    string        `json:"service_level"`
	Instructions    string        `json:"instructions"`
	Parcels         []parcelInput `json:"parcels"`
}

type shipmentDTO struct {
	ID              string  `json:"id"`
	DepotID         string  `json:"depot_id"`
	DestinationZone string  `json:"destination_zone"`
	ServiceLevel    string  `json:"service_level"`
	Status          string  `json:"status"`
	TotalWeightKg   float64 `json:"total_weight_kg"`
	ParcelCount     int     `json:"parcel_count"`
	Instructions    string  `json:"instructions"`
	CreatedAt       string  `json:"created_at"`
}

type parcelDTO struct {
	ID          int64   `json:"id"`
	WeightKg    float64 `json:"weight_kg"`
	LengthCm    int     `json:"length_cm"`
	WidthCm     int     `json:"width_cm"`
	HeightCm    int     `json:"height_cm"`
	Description string  `json:"description"`
}

type shipmentDetailDTO struct {
	shipmentDTO
	Parcels []parcelDTO `json:"parcels"`
}

func (s *Service) handleCreateShipment(w http.ResponseWriter, r *http.Request) {
	var req createShipmentReq
	if err := decodeJSON(w, r, &req); err != nil {
		handleDecodeErr(w, err)
		return
	}
	if req.DepotID == "" || len(req.DepotID) > 32 {
		writeError(w, http.StatusBadRequest, "invalid depot_id")
		return
	}
	if !validZones[req.DestinationZone] {
		writeError(w, http.StatusBadRequest, "invalid destination_zone")
		return
	}
	if !validServiceLevels[req.ServiceLevel] {
		writeError(w, http.StatusBadRequest, "invalid service_level")
		return
	}
	if len(req.Instructions) > 1000 {
		writeError(w, http.StatusBadRequest, "instructions exceeds 1000 characters")
		return
	}
	if err := validateParcels(req.Parcels, 100); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	if s.faults.Enabled("F03") {
		score, ok := optimizeLoadSplit(r.Context(), req.Parcels)
		if !ok {
			return
		}
		s.lastStat.Store(score)
	}

	db, ctx, cancel := s.store.Acquire(r.Context())
	defer cancel()

	var exists int
	if err := db.QueryRowContext(ctx, `SELECT 1 FROM depots WHERE id = ?`, req.DepotID).Scan(&exists); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeError(w, http.StatusNotFound, "depot not found")
			return
		}
		writeError(w, http.StatusInternalServerError, "database error")
		return
	}

	totalWeight := 0.0
	for _, p := range req.Parcels {
		totalWeight += p.WeightKg
	}
	totalWeight = round2(totalWeight)

	sid := newID("shp")
	createdAt := time.Now().UTC().Format(time.RFC3339)

	s.writeMu.Lock()
	defer s.writeMu.Unlock()

	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "database error")
		return
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.ExecContext(ctx,
		`INSERT INTO shipments (id, depot_id, destination_zone, service_level, status, total_weight_kg, parcel_count, instructions, created_at)
		 VALUES (?, ?, ?, ?, 'created', ?, ?, ?, ?)`,
		sid, req.DepotID, req.DestinationZone, req.ServiceLevel, totalWeight, len(req.Parcels), req.Instructions, createdAt,
	); err != nil {
		writeError(w, http.StatusInternalServerError, "failed to create shipment")
		return
	}

	for _, p := range req.Parcels {
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO shipment_parcels (shipment_id, weight_kg, length_cm, width_cm, height_cm, description)
			 VALUES (?, ?, ?, ?, ?, ?)`,
			sid, p.WeightKg, p.LengthCm, p.WidthCm, p.HeightCm, p.Description,
		); err != nil {
			writeError(w, http.StatusInternalServerError, "failed to create parcel")
			return
		}
	}

	if err := tx.Commit(); err != nil {
		writeError(w, http.StatusInternalServerError, "failed to commit shipment")
		return
	}

	writeJSON(w, http.StatusCreated, shipmentDTO{
		ID:              sid,
		DepotID:         req.DepotID,
		DestinationZone: req.DestinationZone,
		ServiceLevel:    req.ServiceLevel,
		Status:          "created",
		TotalWeightKg:   totalWeight,
		ParcelCount:     len(req.Parcels),
		Instructions:    req.Instructions,
		CreatedAt:       createdAt,
	})
}

func (s *Service) handleListShipments(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	status := q.Get("status")
	if status != "" && !validStatuses[status] {
		writeError(w, http.StatusBadRequest, "invalid status")
		return
	}
	depotID := q.Get("depot_id")
	if len(depotID) > 32 {
		writeError(w, http.StatusBadRequest, "invalid depot_id")
		return
	}

	var hasMinWeight bool
	var minWeight float64
	if raw := q.Get("min_weight_kg"); raw != "" {
		v, err := strconv.ParseFloat(raw, 64)
		if err != nil || math.IsNaN(v) || math.IsInf(v, 0) || v < 0 || v > 10000 {
			writeError(w, http.StatusBadRequest, "invalid min_weight_kg")
			return
		}
		hasMinWeight = true
		minWeight = v
	}

	sortBy := q.Get("sort_by")
	orderClause := "created_at DESC, id DESC"
	switch sortBy {
	case "", "created_at_desc":
		orderClause = "created_at DESC, id DESC"
	case "created_at_asc":
		orderClause = "created_at ASC, id ASC"
	case "weight_desc":
		orderClause = "total_weight_kg DESC, id ASC"
	case "weight_asc":
		orderClause = "total_weight_kg ASC, id ASC"
	default:
		writeError(w, http.StatusBadRequest, "invalid sort_by")
		return
	}

	limit, err := parseIntParam(q.Get("limit"), 20, 1, 200)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid limit")
		return
	}
	offset, err := parseIntParam(q.Get("offset"), 0, 0, 5000)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid offset")
		return
	}
	instructionsPattern := q.Get("instructions_pattern")
	if len(instructionsPattern) > 64 {
		writeError(w, http.StatusBadRequest, "invalid instructions_pattern")
		return
	}

	var conds []string
	var args []any
	if status != "" {
		conds = append(conds, "status = ?")
		args = append(args, status)
	}
	if depotID != "" {
		conds = append(conds, "depot_id = ?")
		args = append(args, depotID)
	}
	if hasMinWeight {
		conds = append(conds, "total_weight_kg >= ?")
		args = append(args, minWeight)
	}
	where := ""
	if len(conds) > 0 {
		where = "WHERE " + strings.Join(conds, " AND ")
	}

	db, ctx, cancel := s.store.Acquire(r.Context())
	defer cancel()

	var total int
	items := make([]shipmentDTO, 0)

	if instructionsPattern != "" {
		rows, err := db.QueryContext(ctx,
			`SELECT id, depot_id, destination_zone, service_level, status, total_weight_kg, parcel_count, instructions, created_at
			 FROM shipments `+where+` ORDER BY `+orderClause,
			args...,
		)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "database error")
			return
		}
		defer rows.Close()

		allMatched := make([]shipmentDTO, 0)
		useBacktrack := s.faults.Enabled("F09")
		for rows.Next() {
			var sh shipmentDTO
			if err := rows.Scan(&sh.ID, &sh.DepotID, &sh.DestinationZone, &sh.ServiceLevel, &sh.Status, &sh.TotalWeightKg, &sh.ParcelCount, &sh.Instructions, &sh.CreatedAt); err != nil {
				writeError(w, http.StatusInternalServerError, "database error")
				return
			}
			var matched bool
			if useBacktrack {
				var steps int64
				var ok bool
				matched, ok = matchGlobBacktrack(ctx, instructionsPattern, sh.Instructions, &steps)
				if !ok {
					return
				}
			} else {
				matched = matchGlobLinear(instructionsPattern, sh.Instructions)
			}
			if matched {
				allMatched = append(allMatched, sh)
			}
		}
		if err := rows.Err(); err != nil {
			writeError(w, http.StatusInternalServerError, "database error")
			return
		}
		total = len(allMatched)
		if offset < total {
			end := offset + limit
			if end > total {
				end = total
			}
			items = allMatched[offset:end]
		}
	} else {
		if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM shipments "+where, args...).Scan(&total); err != nil {
			writeError(w, http.StatusInternalServerError, "database error")
			return
		}

		listArgs := append(append([]any{}, args...), limit, offset)
		rows, err := db.QueryContext(ctx,
			`SELECT id, depot_id, destination_zone, service_level, status, total_weight_kg, parcel_count, instructions, created_at
			 FROM shipments `+where+` ORDER BY `+orderClause+` LIMIT ? OFFSET ?`,
			listArgs...,
		)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "database error")
			return
		}
		defer rows.Close()

		for rows.Next() {
			var sh shipmentDTO
			if err := rows.Scan(&sh.ID, &sh.DepotID, &sh.DestinationZone, &sh.ServiceLevel, &sh.Status, &sh.TotalWeightKg, &sh.ParcelCount, &sh.Instructions, &sh.CreatedAt); err != nil {
				writeError(w, http.StatusInternalServerError, "database error")
				return
			}
			items = append(items, sh)
		}
		if err := rows.Err(); err != nil {
			writeError(w, http.StatusInternalServerError, "database error")
			return
		}
	}

	if s.faults.Enabled("F04") {
		var shared int64
		for i := 0; i < len(items); i++ {
			for j := i + 1; j < len(items); j++ {
				if ctx.Err() != nil {
					return
				}
				var cnt int64
				if err := db.QueryRowContext(ctx,
					`SELECT COUNT(*) FROM shipment_parcels a
					 JOIN shipment_parcels b ON a.length_cm = b.length_cm AND a.width_cm = b.width_cm
					 WHERE a.shipment_id = ? AND b.shipment_id = ?`,
					items[i].ID, items[j].ID,
				).Scan(&cnt); err != nil {
					if ctx.Err() != nil {
						return
					}
					writeError(w, http.StatusInternalServerError, "database error")
					return
				}
				shared += cnt
			}
		}
		s.lastStat.Store(shared)
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"items":  items,
		"total":  total,
		"limit":  limit,
		"offset": offset,
	})
}

func (s *Service) handleGetShipment(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if id == "" || len(id) > 64 {
		writeError(w, http.StatusBadRequest, "invalid shipment id")
		return
	}

	db, ctx, cancel := s.store.Acquire(r.Context())
	defer cancel()

	var detail shipmentDetailDTO
	err := db.QueryRowContext(ctx,
		`SELECT id, depot_id, destination_zone, service_level, status, total_weight_kg, parcel_count, instructions, created_at
		 FROM shipments WHERE id = ?`, id,
	).Scan(&detail.ID, &detail.DepotID, &detail.DestinationZone, &detail.ServiceLevel, &detail.Status, &detail.TotalWeightKg, &detail.ParcelCount, &detail.Instructions, &detail.CreatedAt)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeError(w, http.StatusNotFound, "shipment not found")
			return
		}
		writeError(w, http.StatusInternalServerError, "database error")
		return
	}

	rows, err := db.QueryContext(ctx,
		`SELECT id, weight_kg, length_cm, width_cm, height_cm, description
		 FROM shipment_parcels WHERE shipment_id = ? ORDER BY id ASC`, id,
	)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "database error")
		return
	}
	defer rows.Close()

	detail.Parcels = make([]parcelDTO, 0)
	for rows.Next() {
		var p parcelDTO
		if err := rows.Scan(&p.ID, &p.WeightKg, &p.LengthCm, &p.WidthCm, &p.HeightCm, &p.Description); err != nil {
			writeError(w, http.StatusInternalServerError, "database error")
			return
		}
		detail.Parcels = append(detail.Parcels, p)
	}
	if err := rows.Err(); err != nil {
		writeError(w, http.StatusInternalServerError, "database error")
		return
	}

	writeJSON(w, http.StatusOK, detail)
}

type createEventReq struct {
	EventType string `json:"event_type"`
	DepotID   string `json:"depot_id"`
	Note      string `json:"note"`
}

type eventDTO struct {
	ID         string `json:"id"`
	ShipmentID string `json:"shipment_id"`
	EventType  string `json:"event_type"`
	DepotID    string `json:"depot_id"`
	Note       string `json:"note"`
	CreatedAt  string `json:"created_at"`
}

func (s *Service) handleCreateEvent(w http.ResponseWriter, r *http.Request) {
	sid := r.PathValue("id")
	if sid == "" || len(sid) > 64 {
		writeError(w, http.StatusBadRequest, "invalid shipment id")
		return
	}

	var req createEventReq
	if err := decodeJSON(w, r, &req); err != nil {
		handleDecodeErr(w, err)
		return
	}
	if !validEventTypes[req.EventType] {
		writeError(w, http.StatusBadRequest, "invalid event_type")
		return
	}
	if req.DepotID == "" || len(req.DepotID) > 32 {
		writeError(w, http.StatusBadRequest, "invalid depot_id")
		return
	}
	if len(req.Note) > 256 {
		writeError(w, http.StatusBadRequest, "note exceeds 256 characters")
		return
	}

	db, ctx, cancel := s.store.Acquire(r.Context())
	defer cancel()

	var exists int
	if err := db.QueryRowContext(ctx, `SELECT 1 FROM shipments WHERE id = ?`, sid).Scan(&exists); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeError(w, http.StatusNotFound, "shipment not found")
			return
		}
		writeError(w, http.StatusInternalServerError, "database error")
		return
	}
	if err := db.QueryRowContext(ctx, `SELECT 1 FROM depots WHERE id = ?`, req.DepotID).Scan(&exists); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeError(w, http.StatusNotFound, "depot not found")
			return
		}
		writeError(w, http.StatusInternalServerError, "database error")
		return
	}

	if s.faults.Enabled("F06") && req.EventType == "exception" {
		rows, err := db.QueryContext(s.store.BaseContext(),
			`SELECT id, shipment_id, event_type, depot_id, note, created_at
			 FROM shipment_events WHERE shipment_id = ? ORDER BY created_at DESC`, sid)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "database error")
			return
		}
		for rows.Next() {
			var ev eventDTO
			if err := rows.Scan(&ev.ID, &ev.ShipmentID, &ev.EventType, &ev.DepotID, &ev.Note, &ev.CreatedAt); err != nil {
				_ = rows.Close()
				writeError(w, http.StatusInternalServerError, "database error")
				return
			}
			if ev.EventType == "exception" && ev.DepotID == req.DepotID && ev.Note == req.Note {
				writeJSON(w, http.StatusCreated, ev)
				return
			}
		}
		_ = rows.Close()
	}

	eid := newID("evt")
	createdAt := time.Now().UTC().Format(time.RFC3339)

	if _, err := db.ExecContext(ctx,
		`INSERT INTO shipment_events (id, shipment_id, event_type, depot_id, note, created_at)
		 VALUES (?, ?, ?, ?, ?, ?)`,
		eid, sid, req.EventType, req.DepotID, req.Note, createdAt,
	); err != nil {
		writeError(w, http.StatusInternalServerError, "failed to record event")
		return
	}

	switch req.EventType {
	case "delivered":
		if _, err := db.ExecContext(ctx, `UPDATE shipments SET status = 'delivered' WHERE id = ?`, sid); err != nil {
			writeError(w, http.StatusInternalServerError, "failed to update shipment status")
			return
		}
	case "picked_up", "arrived_at_depot", "departed_depot", "out_for_delivery":
		if _, err := db.ExecContext(ctx, `UPDATE shipments SET status = 'in_transit' WHERE id = ? AND status = 'created'`, sid); err != nil {
			writeError(w, http.StatusInternalServerError, "failed to update shipment status")
			return
		}
	}

	writeJSON(w, http.StatusCreated, eventDTO{
		ID:         eid,
		ShipmentID: sid,
		EventType:  req.EventType,
		DepotID:    req.DepotID,
		Note:       req.Note,
		CreatedAt:  createdAt,
	})
}

func (s *Service) handleListEvents(w http.ResponseWriter, r *http.Request) {
	sid := r.PathValue("id")
	if sid == "" || len(sid) > 64 {
		writeError(w, http.StatusBadRequest, "invalid shipment id")
		return
	}
	limit, err := parseIntParam(r.URL.Query().Get("limit"), 20, 1, 100)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid limit")
		return
	}
	offset, err := parseIntParam(r.URL.Query().Get("offset"), 0, 0, 1000)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid offset")
		return
	}

	db, ctx, cancel := s.store.Acquire(r.Context())
	defer cancel()

	var exists int
	if err := db.QueryRowContext(ctx, `SELECT 1 FROM shipments WHERE id = ?`, sid).Scan(&exists); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeError(w, http.StatusNotFound, "shipment not found")
			return
		}
		writeError(w, http.StatusInternalServerError, "database error")
		return
	}

	var total int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM shipment_events WHERE shipment_id = ?`, sid).Scan(&total); err != nil {
		writeError(w, http.StatusInternalServerError, "database error")
		return
	}

	rows, err := db.QueryContext(ctx,
		`SELECT id, shipment_id, event_type, depot_id, note, created_at
		 FROM shipment_events WHERE shipment_id = ? ORDER BY created_at ASC, id ASC LIMIT ? OFFSET ?`,
		sid, limit, offset,
	)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "database error")
		return
	}
	defer rows.Close()

	items := make([]eventDTO, 0)
	for rows.Next() {
		var ev eventDTO
		if err := rows.Scan(&ev.ID, &ev.ShipmentID, &ev.EventType, &ev.DepotID, &ev.Note, &ev.CreatedAt); err != nil {
			writeError(w, http.StatusInternalServerError, "database error")
			return
		}
		items = append(items, ev)
	}
	if err := rows.Err(); err != nil {
		writeError(w, http.StatusInternalServerError, "database error")
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"items":  items,
		"total":  total,
		"limit":  limit,
		"offset": offset,
	})
}

type quoteReq struct {
	DestinationZones []string      `json:"destination_zones"`
	ServiceLevel     string        `json:"service_level"`
	Parcels          []parcelInput `json:"parcels"`
}

type quoteLineDTO struct {
	DestinationZone  string  `json:"destination_zone"`
	ServiceLevel     string  `json:"service_level"`
	BillableWeightKg float64 `json:"billable_weight_kg"`
	PriceEUR         float64 `json:"price_eur"`
}

func (s *Service) handleCreateQuote(w http.ResponseWriter, r *http.Request) {
	var req quoteReq
	if err := decodeJSON(w, r, &req); err != nil {
		handleDecodeErr(w, err)
		return
	}
	if len(req.DestinationZones) < 1 || len(req.DestinationZones) > 20 {
		writeError(w, http.StatusBadRequest, "destination_zones must contain between 1 and 20 items")
		return
	}
	if !validServiceLevels[req.ServiceLevel] {
		writeError(w, http.StatusBadRequest, "invalid service_level")
		return
	}
	maxParcels := 100
	if s.faults.Enabled("F02") {
		maxParcels = 0
	}
	if err := validateParcels(req.Parcels, maxParcels); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	if s.faults.Enabled("F02") {
		var compatible int64
		n := len(req.Parcels)
		for i := 0; i < n; i++ {
			if i&63 == 0 && r.Context().Err() != nil {
				return
			}
			a := req.Parcels[i]
			for j := i + 1; j < n; j++ {
				b := req.Parcels[j]
				fitsDirect := a.LengthCm >= b.LengthCm && a.WidthCm >= b.WidthCm
				fitsRotated := a.LengthCm >= b.WidthCm && a.WidthCm >= b.LengthCm
				if (fitsDirect || fitsRotated) && a.WeightKg >= b.WeightKg*0.5 {
					compatible++
				}
			}
		}
		s.lastStat.Store(compatible)
	}

	seen := make(map[string]bool)
	uniqueZones := make([]string, 0, len(req.DestinationZones))
	for _, z := range req.DestinationZones {
		if !validZones[z] {
			writeError(w, http.StatusBadRequest, "invalid destination_zone")
			return
		}
		if !seen[z] {
			seen[z] = true
			uniqueZones = append(uniqueZones, z)
		}
	}

	billableWeight := 0.0
	rawWeight := 0.0
	volUnits := 0
	for _, p := range req.Parcels {
		rawWeight += p.WeightKg
		volUnits += (p.LengthCm * p.WidthCm * p.HeightCm) / 5000
		volumetric := float64(p.LengthCm*p.WidthCm*p.HeightCm) / 5000.0
		if volumetric > p.WeightKg {
			billableWeight += volumetric
		} else {
			billableWeight += p.WeightKg
		}
	}
	billableWeight = round2(billableWeight)

	if s.faults.Enabled("F07") && req.ServiceLevel == "economy" {
		billableUnits := int(rawWeight) + volUnits
		unitCents := int(math.Round(rawWeight*100)) / billableUnits
		s.lastStat.Store(int64(unitCents))
	}

	rateMultiplier := 1.0
	switch req.ServiceLevel {
	case "express":
		rateMultiplier = 1.65
	case "economy":
		rateMultiplier = 0.85
	}

	quotes := make([]quoteLineDTO, 0, len(uniqueZones))
	totalEUR := 0.0
	for _, z := range uniqueZones {
		base := 4.50
		if strings.HasPrefix(z, "EU-") {
			base = 9.50
		}
		price := round2((base + billableWeight*1.20) * rateMultiplier)
		totalEUR += price
		quotes = append(quotes, quoteLineDTO{
			DestinationZone:  z,
			ServiceLevel:     req.ServiceLevel,
			BillableWeightKg: billableWeight,
			PriceEUR:         price,
		})
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"currency":  "EUR",
		"quotes":    quotes,
		"total_eur": round2(totalEUR),
	})
}

type createPickupReq struct {
	DepotID     string `json:"depot_id"`
	PickupDate  string `json:"pickup_date"`
	WindowStart string `json:"window_start"`
	WindowEnd   string `json:"window_end"`
	Note        string `json:"note"`
}

type pickupDTO struct {
	ID            string `json:"id"`
	DepotID       string `json:"depot_id"`
	PickupDate    string `json:"pickup_date"`
	WindowStart   string `json:"window_start"`
	WindowEnd     string `json:"window_end"`
	ShipmentCount int    `json:"shipment_count"`
	Note          string `json:"note"`
	Status        string `json:"status"`
	CreatedAt     string `json:"created_at"`
}

func (s *Service) handleCreatePickup(w http.ResponseWriter, r *http.Request) {
	var req createPickupReq
	if err := decodeJSON(w, r, &req); err != nil {
		handleDecodeErr(w, err)
		return
	}
	if req.DepotID == "" || len(req.DepotID) > 32 {
		writeError(w, http.StatusBadRequest, "invalid depot_id")
		return
	}
	if _, err := time.Parse("2006-01-02", req.PickupDate); err != nil {
		writeError(w, http.StatusBadRequest, "invalid pickup_date")
		return
	}
	if !timeHHMM.MatchString(req.WindowStart) || !timeHHMM.MatchString(req.WindowEnd) || req.WindowEnd <= req.WindowStart {
		writeError(w, http.StatusBadRequest, "invalid pickup window")
		return
	}
	if len(req.Note) > 500 {
		writeError(w, http.StatusBadRequest, "note exceeds 500 characters")
		return
	}

	db, ctx, cancel := s.store.Acquire(r.Context())
	defer cancel()

	if s.faults.Enabled("F05") {
		tx, err := db.BeginTx(ctx, nil)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "database error")
			return
		}
		defer func() { _ = tx.Rollback() }()

		var exists int
		if err := tx.QueryRowContext(ctx, `SELECT 1 FROM depots WHERE id = ?`, req.DepotID).Scan(&exists); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				writeError(w, http.StatusNotFound, "depot not found")
				return
			}
			writeError(w, http.StatusInternalServerError, "database error")
			return
		}

		var pendingCount int
		var pendingWeight float64
		if err := tx.QueryRowContext(ctx,
			`SELECT COUNT(DISTINCT s.id), COALESCE(SUM(p.weight_kg), 0)
			 FROM shipments s LEFT JOIN shipment_parcels p ON p.shipment_id = s.id
			 WHERE s.depot_id = ? AND s.status = 'created'`,
			req.DepotID,
		).Scan(&pendingCount, &pendingWeight); err != nil {
			writeError(w, http.StatusInternalServerError, "database error")
			return
		}
		s.lastStat.Store(int64(pendingWeight * 100))

		var scheduledCount int
		if err := tx.QueryRowContext(ctx,
			`SELECT COUNT(*) FROM pickups WHERE depot_id = ? AND pickup_date = ?`,
			req.DepotID, req.PickupDate,
		).Scan(&scheduledCount); err != nil {
			writeError(w, http.StatusInternalServerError, "database error")
			return
		}

		pid := newID("pku")
		createdAt := time.Now().UTC().Format(time.RFC3339)
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO pickups (id, depot_id, pickup_date, window_start, window_end, shipment_count, note, status, created_at)
			 VALUES (?, ?, ?, ?, ?, ?, ?, 'scheduled', ?)`,
			pid, req.DepotID, req.PickupDate, req.WindowStart, req.WindowEnd, pendingCount, req.Note, createdAt,
		); err != nil {
			writeError(w, http.StatusInternalServerError, "failed to schedule pickup")
			return
		}

		if err := tx.Commit(); err != nil {
			writeError(w, http.StatusInternalServerError, "failed to schedule pickup")
			return
		}

		writeJSON(w, http.StatusCreated, pickupDTO{
			ID:            pid,
			DepotID:       req.DepotID,
			PickupDate:    req.PickupDate,
			WindowStart:   req.WindowStart,
			WindowEnd:     req.WindowEnd,
			ShipmentCount: pendingCount,
			Note:          req.Note,
			Status:        "scheduled",
			CreatedAt:     createdAt,
		})
		return
	}

	var exists int
	if err := db.QueryRowContext(ctx, `SELECT 1 FROM depots WHERE id = ?`, req.DepotID).Scan(&exists); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeError(w, http.StatusNotFound, "depot not found")
			return
		}
		writeError(w, http.StatusInternalServerError, "database error")
		return
	}

	var pendingCount int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM shipments WHERE depot_id = ? AND status = 'created'`, req.DepotID).Scan(&pendingCount); err != nil {
		writeError(w, http.StatusInternalServerError, "database error")
		return
	}

	pid := newID("pku")
	createdAt := time.Now().UTC().Format(time.RFC3339)

	if _, err := db.ExecContext(ctx,
		`INSERT INTO pickups (id, depot_id, pickup_date, window_start, window_end, shipment_count, note, status, created_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, 'scheduled', ?)`,
		pid, req.DepotID, req.PickupDate, req.WindowStart, req.WindowEnd, pendingCount, req.Note, createdAt,
	); err != nil {
		writeError(w, http.StatusInternalServerError, "failed to schedule pickup")
		return
	}

	writeJSON(w, http.StatusCreated, pickupDTO{
		ID:            pid,
		DepotID:       req.DepotID,
		PickupDate:    req.PickupDate,
		WindowStart:   req.WindowStart,
		WindowEnd:     req.WindowEnd,
		ShipmentCount: pendingCount,
		Note:          req.Note,
		Status:        "scheduled",
		CreatedAt:     createdAt,
	})
}

type depotDTO struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	City          string `json:"city"`
	Zone          string `json:"zone"`
	DailyCapacity int    `json:"daily_capacity"`
}

func (s *Service) handleListDepots(w http.ResponseWriter, r *http.Request) {
	db, ctx, cancel := s.store.Acquire(r.Context())
	defer cancel()

	rows, err := db.QueryContext(ctx, `SELECT id, name, city, zone, daily_capacity FROM depots ORDER BY id ASC`)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "database error")
		return
	}
	defer rows.Close()

	items := make([]depotDTO, 0)
	for rows.Next() {
		var d depotDTO
		if err := rows.Scan(&d.ID, &d.Name, &d.City, &d.Zone, &d.DailyCapacity); err != nil {
			writeError(w, http.StatusInternalServerError, "database error")
			return
		}
		items = append(items, d)
	}
	if err := rows.Err(); err != nil {
		writeError(w, http.StatusInternalServerError, "database error")
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

type reportBucketDTO struct {
	BucketStart   string  `json:"bucket_start"`
	ShipmentCount int     `json:"shipment_count"`
	TotalWeightKg float64 `json:"total_weight_kg"`
}

func (s *Service) handleDailyReport(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	fromStr := q.Get("from")
	toStr := q.Get("to")
	fromDate, err := time.Parse("2006-01-02", fromStr)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid from date")
		return
	}
	toDate, err := time.Parse("2006-01-02", toStr)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid to date")
		return
	}
	if toDate.Before(fromDate) {
		writeError(w, http.StatusBadRequest, "to must not be before from")
		return
	}
	if !s.faults.Enabled("F01") && toDate.After(fromDate.AddDate(0, 0, 90)) {
		writeError(w, http.StatusBadRequest, "date range must not exceed 90 days")
		return
	}

	intervalMin, err := parseIntParam(q.Get("interval_minutes"), 60, 1, 1440)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid interval_minutes")
		return
	}
	depotID := q.Get("depot_id")
	if len(depotID) > 32 {
		writeError(w, http.StatusBadRequest, "invalid depot_id")
		return
	}

	startTime := fromDate.UTC()
	endTime := toDate.UTC().Add(24 * time.Hour)
	interval := time.Duration(intervalMin) * time.Minute

	db, ctx, cancel := s.store.Acquire(r.Context())
	defer cancel()

	query := `SELECT created_at, total_weight_kg FROM shipments WHERE created_at >= ? AND created_at < ?`
	args := []any{startTime.Format(time.RFC3339), endTime.Format(time.RFC3339)}
	if depotID != "" {
		query += ` AND depot_id = ?`
		args = append(args, depotID)
	}

	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "database error")
		return
	}
	defer rows.Close()

	type agg struct {
		count  int
		weight float64
	}
	sparse := make(map[int64]agg)
	totalShipments := 0
	for rows.Next() {
		var tsStr string
		var wgt float64
		if err := rows.Scan(&tsStr, &wgt); err != nil {
			writeError(w, http.StatusInternalServerError, "database error")
			return
		}
		ts, err := time.Parse(time.RFC3339, tsStr)
		if err != nil {
			continue
		}
		idx := int64(ts.Sub(startTime) / interval)
		a := sparse[idx]
		a.count++
		a.weight += wgt
		sparse[idx] = a
		totalShipments++
	}
	if err := rows.Err(); err != nil {
		writeError(w, http.StatusInternalServerError, "database error")
		return
	}

	var buckets []reportBucketDTO
	numBuckets := (endTime.Unix() - startTime.Unix()) / int64(intervalMin*60)
	if s.faults.Enabled("F01") {
		buckets = make([]reportBucketDTO, numBuckets)
		cur := startTime
		for i := int64(0); i < numBuckets; i++ {
			b := reportBucketDTO{
				BucketStart: cur.Format(time.RFC3339),
			}
			if a, ok := sparse[i]; ok {
				b.ShipmentCount = a.count
				b.TotalWeightKg = round2(a.weight)
			}
			buckets[i] = b
			cur = cur.Add(interval)
		}
	} else {
		buckets = make([]reportBucketDTO, 0, len(sparse))
		for i := int64(0); i < numBuckets; i++ {
			if a, ok := sparse[i]; ok {
				buckets = append(buckets, reportBucketDTO{
					BucketStart:   startTime.Add(time.Duration(i) * interval).Format(time.RFC3339),
					ShipmentCount: a.count,
					TotalWeightKg: round2(a.weight),
				})
			}
		}
	}

	resp := map[string]any{
		"from":             fromStr,
		"to":               toStr,
		"interval_minutes": intervalMin,
		"total_shipments":  totalShipments,
		"buckets":          buckets,
	}
	if depotID != "" {
		resp["depot_id"] = depotID
	}
	writeJSON(w, http.StatusOK, resp)
}

func optimizeLoadSplit(ctx interface{ Err() error }, parcels []parcelInput) (int64, bool) {
	if len(parcels) <= 1 {
		return 0, true
	}
	weights := make([]float64, len(parcels))
	vols := make([]float64, len(parcels))
	for i, p := range parcels {
		weights[i] = p.WeightKg
		vols[i] = float64(p.LengthCm*p.WidthCm*p.HeightCm) / 5000.0
	}
	best := math.MaxFloat64
	var calls int64
	cancelled := false

	var search func(idx int, wDiff, vDiff float64)
	search = func(idx int, wDiff, vDiff float64) {
		if cancelled {
			return
		}
		calls++
		if calls&4095 == 0 && ctx.Err() != nil {
			cancelled = true
			return
		}
		if idx == len(weights) {
			score := math.Abs(wDiff) + math.Abs(vDiff)
			if score < best {
				best = score
			}
			return
		}
		search(idx+1, wDiff+weights[idx], vDiff+vols[idx])
		search(idx+1, wDiff-weights[idx], vDiff-vols[idx])
	}
	// Anchor the first parcel in group A to avoid mirror duplicates.
	search(1, weights[0], vols[0])
	if cancelled {
		return 0, false
	}
	return int64(best * 100), true
}

func parseIntParam(raw string, def, min, max int) (int, error) {
	if raw == "" {
		return def, nil
	}
	v, err := strconv.Atoi(raw)
	if err != nil || v < min || v > max {
		return 0, errors.New("out of range")
	}
	return v, nil
}

func (s *Service) acquireDepotLock(ctx context.Context, depotID string) (func(), bool) {
	s.depotLockMu.Lock()
	ch, ok := s.depotLocks[depotID]
	if !ok {
		ch = make(chan struct{}, 1)
		s.depotLocks[depotID] = ch
	}
	s.depotLockMu.Unlock()

	select {
	case ch <- struct{}{}:
		return func() { <-ch }, true
	case <-ctx.Done():
		return nil, false
	}
}

type cancelShipmentReq struct {
	Reason string `json:"reason"`
}

func (s *Service) handleCancelShipment(w http.ResponseWriter, r *http.Request) {
	sid := r.PathValue("id")
	if sid == "" || len(sid) > 64 {
		writeError(w, http.StatusBadRequest, "invalid shipment id")
		return
	}

	var req cancelShipmentReq
	if r.Body != nil && r.ContentLength != 0 {
		if err := decodeJSON(w, r, &req); err != nil && !errors.Is(err, io.EOF) {
			handleDecodeErr(w, err)
			return
		}
	}
	if len(req.Reason) > 256 {
		writeError(w, http.StatusBadRequest, "reason exceeds 256 characters")
		return
	}

	db, ctx, cancel := s.store.Acquire(r.Context())
	defer cancel()

	var sh shipmentDTO
	if err := db.QueryRowContext(ctx,
		`SELECT id, depot_id, destination_zone, service_level, status, total_weight_kg, parcel_count, instructions, created_at
		 FROM shipments WHERE id = ?`, sid,
	).Scan(&sh.ID, &sh.DepotID, &sh.DestinationZone, &sh.ServiceLevel, &sh.Status, &sh.TotalWeightKg, &sh.ParcelCount, &sh.Instructions, &sh.CreatedAt); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeError(w, http.StatusNotFound, "shipment not found")
			return
		}
		writeError(w, http.StatusInternalServerError, "database error")
		return
	}

	if sh.Status == "delivered" || sh.Status == "cancelled" {
		writeError(w, http.StatusConflict, "shipment cannot be cancelled in current status")
		return
	}

	if s.faults.Enabled("F08") && sh.Status == "in_transit" {
		var auditDepotID string
		_ = db.QueryRowContext(ctx,
			`SELECT depot_id FROM shipment_events WHERE shipment_id = ? AND event_type = 'label_created' ORDER BY created_at ASC LIMIT 1`,
			sid,
		).Scan(&auditDepotID)
		eid := newID("evt")
		createdAt := time.Now().UTC().Format(time.RFC3339)
		if _, err := db.ExecContext(ctx,
			`INSERT INTO shipment_events (id, shipment_id, event_type, depot_id, note, created_at)
			 VALUES (?, ?, 'exception', ?, ?, ?)`,
			eid, sid, auditDepotID, req.Reason, createdAt,
		); err != nil {
			writeError(w, http.StatusInternalServerError, "failed to record cancellation")
			return
		}
	}

	if _, err := db.ExecContext(ctx, `UPDATE shipments SET status = 'cancelled' WHERE id = ?`, sid); err != nil {
		writeError(w, http.StatusInternalServerError, "failed to cancel shipment")
		return
	}
	sh.Status = "cancelled"
	writeJSON(w, http.StatusOK, sh)
}

type createTransferReq struct {
	FromDepotID   string `json:"from_depot_id"`
	ToDepotID     string `json:"to_depot_id"`
	ShipmentCount int    `json:"shipment_count"`
	Note          string `json:"note"`
}

type transferDTO struct {
	ID            string `json:"id"`
	FromDepotID   string `json:"from_depot_id"`
	ToDepotID     string `json:"to_depot_id"`
	ShipmentCount int    `json:"shipment_count"`
	Note          string `json:"note"`
	Status        string `json:"status"`
	CreatedAt     string `json:"created_at"`
}

func (s *Service) handleCreateTransfer(w http.ResponseWriter, r *http.Request) {
	var req createTransferReq
	if err := decodeJSON(w, r, &req); err != nil {
		handleDecodeErr(w, err)
		return
	}
	if req.FromDepotID == "" || len(req.FromDepotID) > 32 || req.ToDepotID == "" || len(req.ToDepotID) > 32 {
		writeError(w, http.StatusBadRequest, "invalid depot id")
		return
	}
	if req.FromDepotID == req.ToDepotID {
		writeError(w, http.StatusBadRequest, "from_depot_id and to_depot_id must differ")
		return
	}
	if req.ShipmentCount < 1 || req.ShipmentCount > 100 {
		writeError(w, http.StatusBadRequest, "shipment_count must be between 1 and 100")
		return
	}
	if len(req.Note) > 256 {
		writeError(w, http.StatusBadRequest, "note exceeds 256 characters")
		return
	}

	db, ctx, cancel := s.store.Acquire(r.Context())
	defer cancel()

	if s.faults.Enabled("F10") {
		unlockFrom, ok := s.acquireDepotLock(ctx, req.FromDepotID)
		if !ok {
			return
		}
		defer unlockFrom()

		var exists int
		if err := db.QueryRowContext(ctx, `SELECT 1 FROM depots WHERE id = ?`, req.FromDepotID).Scan(&exists); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				writeError(w, http.StatusNotFound, "depot not found")
				return
			}
			writeError(w, http.StatusInternalServerError, "database error")
			return
		}
		var pendingCnt int64
		var pendingWeight float64
		_ = db.QueryRowContext(ctx,
			`SELECT COUNT(DISTINCT s.id), COALESCE(SUM(p.weight_kg), 0)
			 FROM shipments s LEFT JOIN shipment_parcels p ON p.shipment_id = s.id
			 WHERE s.depot_id = ? AND s.status = 'created'`,
			req.FromDepotID,
		).Scan(&pendingCnt, &pendingWeight)
		s.lastStat.Store(pendingCnt + int64(pendingWeight))

		unlockTo, ok := s.acquireDepotLock(ctx, req.ToDepotID)
		if !ok {
			return
		}
		defer unlockTo()

		if err := db.QueryRowContext(ctx, `SELECT 1 FROM depots WHERE id = ?`, req.ToDepotID).Scan(&exists); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				writeError(w, http.StatusNotFound, "depot not found")
				return
			}
			writeError(w, http.StatusInternalServerError, "database error")
			return
		}
	} else {
		pair := []string{req.FromDepotID, req.ToDepotID}
		sort.Strings(pair)
		unlockFirst, ok := s.acquireDepotLock(ctx, pair[0])
		if !ok {
			return
		}
		defer unlockFirst()
		unlockSecond, ok := s.acquireDepotLock(ctx, pair[1])
		if !ok {
			return
		}
		defer unlockSecond()

		for _, did := range pair {
			var exists int
			if err := db.QueryRowContext(ctx, `SELECT 1 FROM depots WHERE id = ?`, did).Scan(&exists); err != nil {
				if errors.Is(err, sql.ErrNoRows) {
					writeError(w, http.StatusNotFound, "depot not found")
					return
				}
				writeError(w, http.StatusInternalServerError, "database error")
				return
			}
		}
	}

	tid := newID("trf")
	createdAt := time.Now().UTC().Format(time.RFC3339)
	s.writeMu.Lock()
	_, err := db.ExecContext(ctx,
		`INSERT INTO transfers (id, from_depot_id, to_depot_id, shipment_count, note, status, created_at)
		 VALUES (?, ?, ?, ?, ?, 'scheduled', ?)`,
		tid, req.FromDepotID, req.ToDepotID, req.ShipmentCount, req.Note, createdAt,
	)
	s.writeMu.Unlock()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to schedule transfer")
		return
	}

	writeJSON(w, http.StatusCreated, transferDTO{
		ID:            tid,
		FromDepotID:   req.FromDepotID,
		ToDepotID:     req.ToDepotID,
		ShipmentCount: req.ShipmentCount,
		Note:          req.Note,
		Status:        "scheduled",
		CreatedAt:     createdAt,
	})
}

type createManifestReq struct {
	DepotID      string   `json:"depot_id"`
	ManifestDate string   `json:"manifest_date"`
	BatchCode    string   `json:"batch_code"`
	ShipmentIDs  []string `json:"shipment_ids"`
}

type manifestDTO struct {
	ID            string  `json:"id"`
	DepotID       string  `json:"depot_id"`
	ManifestDate  string  `json:"manifest_date"`
	BatchCode     string  `json:"batch_code"`
	ShipmentCount int     `json:"shipment_count"`
	TotalWeightKg float64 `json:"total_weight_kg"`
	Digest        string  `json:"digest"`
	CreatedAt     string  `json:"created_at"`
}

func (s *Service) handleCreateManifest(w http.ResponseWriter, r *http.Request) {
	var req createManifestReq
	if err := decodeJSON(w, r, &req); err != nil {
		handleDecodeErr(w, err)
		return
	}
	if req.DepotID == "" || len(req.DepotID) > 32 {
		writeError(w, http.StatusBadRequest, "invalid depot_id")
		return
	}
	if _, err := time.Parse("2006-01-02", req.ManifestDate); err != nil {
		writeError(w, http.StatusBadRequest, "invalid manifest_date")
		return
	}
	if req.BatchCode == "" || len(req.BatchCode) > 64 {
		writeError(w, http.StatusBadRequest, "invalid batch_code")
		return
	}
	if len(req.ShipmentIDs) < 1 {
		writeError(w, http.StatusBadRequest, "shipment_ids must contain at least 1 item")
		return
	}
	if !s.faults.Enabled("F13") && len(req.ShipmentIDs) > 100 {
		writeError(w, http.StatusBadRequest, "shipment_ids exceeds 100 items")
		return
	}
	for _, id := range req.ShipmentIDs {
		if id == "" || len(id) > 64 {
			writeError(w, http.StatusBadRequest, "invalid shipment id in shipment_ids")
			return
		}
	}

	db, ctx, cancel := s.store.Acquire(r.Context())
	defer cancel()

	var exists int
	if err := db.QueryRowContext(ctx, `SELECT 1 FROM depots WHERE id = ?`, req.DepotID).Scan(&exists); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeError(w, http.StatusNotFound, "depot not found")
			return
		}
		writeError(w, http.StatusInternalServerError, "database error")
		return
	}

	placeholders := strings.Repeat("?,", len(req.ShipmentIDs))
	placeholders = placeholders[:len(placeholders)-1]
	args := make([]any, len(req.ShipmentIDs))
	for i, id := range req.ShipmentIDs {
		args[i] = id
	}

	rows, err := db.QueryContext(ctx,
		`SELECT id, total_weight_kg, parcel_count FROM shipments WHERE id IN (`+placeholders+`)`,
		args...,
	)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "database error")
		return
	}
	defer rows.Close()

	hasher := sha256.New()
	hasher.Write([]byte(req.DepotID + "|" + req.ManifestDate + "|" + req.BatchCode))
	matchedCount := 0
	totalWeight := 0.0
	for rows.Next() {
		var sid string
		var wt float64
		var pcnt int
		if err := rows.Scan(&sid, &wt, &pcnt); err != nil {
			writeError(w, http.StatusInternalServerError, "database error")
			return
		}
		matchedCount++
		totalWeight += wt
		fmt.Fprintf(hasher, "|%s:%.2f:%d", sid, wt, pcnt)
	}
	if err := rows.Err(); err != nil {
		writeError(w, http.StatusInternalServerError, "database error")
		return
	}
	if matchedCount == 0 {
		writeError(w, http.StatusNotFound, "no matching shipments found")
		return
	}

	if s.faults.Enabled("F12") {
		s.manifestMu.Lock()
		pRows, pErr := db.QueryContext(ctx,
			`SELECT p.shipment_id, p.weight_kg, p.length_cm, p.width_cm, p.height_cm
			 FROM shipment_parcels p
			 JOIN shipments s ON s.id = p.shipment_id
			 WHERE s.depot_id = ?`, req.DepotID)
		if pErr == nil {
			var lines []string
			for pRows.Next() {
				var sid string
				var wt float64
				var l, wd, h int
				if err := pRows.Scan(&sid, &wt, &l, &wd, &h); err == nil {
					lines = append(lines, fmt.Sprintf("%s:%.2f:%dx%dx%d", sid, wt, l, wd, h))
				}
			}
			_ = pRows.Close()
			if len(lines) > 0 {
				var acc [32]byte
				for round := 0; round < 3600; round++ {
					if round&15 == 0 && ctx.Err() != nil {
						s.manifestMu.Unlock()
						return
					}
					for _, ln := range lines {
						h := sha256.New()
						h.Write(acc[:])
						h.Write([]byte(ln))
						h.Sum(acc[:0])
					}
				}
				hasher.Write(acc[:])
			}
		}
		s.manifestMu.Unlock()
	}

	digestBytes := hasher.Sum(nil)
	digest := hex.EncodeToString(digestBytes)
	totalWeight = round2(totalWeight)

	mid := newID("mnf")
	createdAt := time.Now().UTC().Format(time.RFC3339)

	s.writeMu.Lock()
	_, err = db.ExecContext(ctx,
		`INSERT INTO manifests (id, depot_id, manifest_date, batch_code, shipment_count, total_weight_kg, digest, created_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		mid, req.DepotID, req.ManifestDate, req.BatchCode, matchedCount, totalWeight, digest, createdAt,
	)
	s.writeMu.Unlock()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to create manifest")
		return
	}

	if s.faults.Enabled("F11") {
		snapshot := make([]byte, 3*1024*1024)
		for i := 0; i < len(snapshot); i += 4096 {
			snapshot[i] = digestBytes[i%len(digestBytes)]
		}
		key := req.DepotID + "|" + req.ManifestDate + "|" + req.BatchCode
		s.manifestCacheMu.Lock()
		s.manifestCache[key] = snapshot
		s.manifestCacheMu.Unlock()
	}

	writeJSON(w, http.StatusCreated, manifestDTO{
		ID:            mid,
		DepotID:       req.DepotID,
		ManifestDate:  req.ManifestDate,
		BatchCode:     req.BatchCode,
		ShipmentCount: matchedCount,
		TotalWeightKg: totalWeight,
		Digest:        digest,
		CreatedAt:     createdAt,
	})
}

func matchGlobLinear(pattern, text string) bool {
	pi, ti := 0, 0
	starIdx, matchIdx := -1, 0
	for ti < len(text) {
		if pi < len(pattern) && (pattern[pi] == '?' || pattern[pi] == text[ti]) {
			pi++
			ti++
		} else if pi < len(pattern) && pattern[pi] == '*' {
			starIdx = pi
			matchIdx = ti
			pi++
		} else if starIdx != -1 {
			pi = starIdx + 1
			matchIdx++
			ti = matchIdx
		} else {
			return false
		}
	}
	for pi < len(pattern) && pattern[pi] == '*' {
		pi++
	}
	return pi == len(pattern)
}

func matchGlobBacktrack(ctx context.Context, pattern, text string, steps *int64) (bool, bool) {
	*steps++
	if *steps&4095 == 0 && ctx.Err() != nil {
		return false, false
	}
	if len(pattern) == 0 {
		return len(text) == 0, true
	}
	if pattern[0] == '*' {
		for i := 0; i <= len(text); i++ {
			m, ok := matchGlobBacktrack(ctx, pattern[1:], text[i:], steps)
			if !ok {
				return false, false
			}
			if m {
				return true, true
			}
		}
		return false, true
	}
	if len(text) > 0 && (pattern[0] == '?' || pattern[0] == text[0]) {
		return matchGlobBacktrack(ctx, pattern[1:], text[1:], steps)
	}
	return false, true
}
