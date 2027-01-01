package service

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

func newTestService(t *testing.T) (*Service, *httptest.Server, *httptest.Server) {
	t.Helper()
	store, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	svc := NewService(store, ParseFaults("none"))
	apiSrv := httptest.NewServer(svc.APIHandler())
	adminSrv := httptest.NewServer(svc.AdminHandler())
	t.Cleanup(apiSrv.Close)
	t.Cleanup(adminSrv.Close)
	return svc, apiSrv, adminSrv
}

func TestOpenAPIValid(t *testing.T) {
	_, apiSrv, _ := newTestService(t)
	resp, err := http.Get(apiSrv.URL + "/openapi.json")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status=%d", resp.StatusCode)
	}
	var doc map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&doc); err != nil {
		t.Fatalf("invalid JSON: %v", err)
	}
	paths, ok := doc["paths"].(map[string]any)
	if !ok || len(paths) != 10 {
		t.Fatalf("expected 10 path items (12 operations), got %v", len(paths))
	}
}

func TestAllEndpointsAndReset(t *testing.T) {
	_, apiSrv, adminSrv := newTestService(t)

	// GET /depots
	resp, err := http.Get(apiSrv.URL + "/depots")
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("GET /depots failed: err=%v status=%v", err, resp.StatusCode)
	}
	resp.Body.Close()

	// GET /shipments
	resp, err = http.Get(apiSrv.URL + "/shipments?limit=5&offset=0&sort_by=created_at_desc")
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("GET /shipments failed: err=%v status=%v", err, resp.StatusCode)
	}
	var listRes struct {
		Total int `json:"total"`
		Items []struct {
			ID string `json:"id"`
		} `json:"items"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&listRes)
	resp.Body.Close()
	if listRes.Total != seedShipmentCount || len(listRes.Items) != 5 {
		t.Fatalf("unexpected shipments total=%d len=%d", listRes.Total, len(listRes.Items))
	}

	// GET /shipments/{id}
	resp, err = http.Get(apiSrv.URL + "/shipments/" + listRes.Items[0].ID)
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("GET /shipments/{id} failed: err=%v status=%v", err, resp.StatusCode)
	}
	resp.Body.Close()

	// GET /shipments/{id}/events
	resp, err = http.Get(apiSrv.URL + "/shipments/" + listRes.Items[0].ID + "/events")
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("GET /shipments/{id}/events failed: err=%v status=%v", err, resp.StatusCode)
	}
	resp.Body.Close()

	// POST /shipments
	body := `{"depot_id":"dep-ber-01","destination_zone":"DE-BY","service_level":"standard","parcels":[{"weight_kg":2.5,"length_cm":30,"width_cm":20,"height_cm":15}]}`
	resp, err = http.Post(apiSrv.URL+"/shipments", "application/json", bytes.NewBufferString(body))
	if err != nil || resp.StatusCode != 201 {
		t.Fatalf("POST /shipments failed: err=%v status=%v", err, resp.StatusCode)
	}
	var created struct {
		ID string `json:"id"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&created)
	resp.Body.Close()

	// POST /shipments/{id}/events
	evBody := `{"event_type":"picked_up","depot_id":"dep-ber-01","note":"Scanned"}`
	resp, err = http.Post(apiSrv.URL+"/shipments/"+created.ID+"/events", "application/json", bytes.NewBufferString(evBody))
	if err != nil || resp.StatusCode != 201 {
		t.Fatalf("POST /shipments/{id}/events failed: err=%v status=%v", err, resp.StatusCode)
	}
	resp.Body.Close()

	// POST /quotes
	qBody := `{"destination_zones":["DE-BE","DE-BE","EU-FR"],"service_level":"express","parcels":[{"weight_kg":2.0,"length_cm":20,"width_cm":20,"height_cm":20}]}`
	resp, err = http.Post(apiSrv.URL+"/quotes", "application/json", bytes.NewBufferString(qBody))
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("POST /quotes failed: err=%v status=%v", err, resp.StatusCode)
	}
	resp.Body.Close()

	// POST /pickups
	pBody := `{"depot_id":"dep-ber-01","pickup_date":"2026-12-31","window_start":"09:00","window_end":"12:00","note":"Gate 1"}`
	resp, err = http.Post(apiSrv.URL+"/pickups", "application/json", bytes.NewBufferString(pBody))
	if err != nil || resp.StatusCode != 201 {
		t.Fatalf("POST /pickups failed: err=%v status=%v", err, resp.StatusCode)
	}
	resp.Body.Close()

	// GET /shipments?instructions_pattern=...
	resp, err = http.Get(apiSrv.URL + "/shipments?instructions_pattern=*reception*&limit=5")
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("GET /shipments with instructions_pattern failed: err=%v status=%v", err, resp.StatusCode)
	}
	resp.Body.Close()

	// POST /shipments/{id}/cancel
	resp, err = http.Post(apiSrv.URL+"/shipments/"+created.ID+"/cancel", "application/json", bytes.NewBufferString(`{"reason":"Test cancel"}`))
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("POST /shipments/{id}/cancel failed: err=%v status=%v", err, resp.StatusCode)
	}
	resp.Body.Close()

	// POST /shipments/{id}/cancel again -> 409 Conflict
	resp, err = http.Post(apiSrv.URL+"/shipments/"+created.ID+"/cancel", "application/json", nil)
	if err != nil || resp.StatusCode != 409 {
		t.Fatalf("expected 409 on repeat cancel, got err=%v status=%v", err, resp.StatusCode)
	}
	resp.Body.Close()

	// POST /transfers
	trBody := `{"from_depot_id":"dep-ber-01","to_depot_id":"dep-mun-01","shipment_count":5,"note":"Rebalance"}`
	resp, err = http.Post(apiSrv.URL+"/transfers", "application/json", bytes.NewBufferString(trBody))
	if err != nil || resp.StatusCode != 201 {
		t.Fatalf("POST /transfers failed: err=%v status=%v", err, resp.StatusCode)
	}
	resp.Body.Close()

	// POST /manifests
	mnBody := `{"depot_id":"dep-ber-01","manifest_date":"2026-12-31","batch_code":"batch-01","shipment_ids":["shp-0001","shp-0002"]}`
	resp, err = http.Post(apiSrv.URL+"/manifests", "application/json", bytes.NewBufferString(mnBody))
	if err != nil || resp.StatusCode != 201 {
		t.Fatalf("POST /manifests failed: err=%v status=%v", err, resp.StatusCode)
	}
	resp.Body.Close()

	// GET /reports/daily
	resp, err = http.Get(apiSrv.URL + "/reports/daily?from=2026-12-01&to=2026-12-07&interval_minutes=60")
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("GET /reports/daily failed: err=%v status=%v", err, resp.StatusCode)
	}
	resp.Body.Close()

	// Validation: bad date span & missing shipment
	resp, err = http.Get(apiSrv.URL + "/reports/daily?from=2020-01-01&to=2026-12-01&interval_minutes=60")
	if err != nil || resp.StatusCode != 400 {
		t.Fatalf("expected 400 for huge report range, got err=%v status=%v", err, resp.StatusCode)
	}
	resp.Body.Close()

	resp, err = http.Get(apiSrv.URL + "/shipments/does-not-exist")
	if err != nil || resp.StatusCode != 404 {
		t.Fatalf("expected 404 for missing shipment, got err=%v status=%v", err, resp.StatusCode)
	}
	resp.Body.Close()

	// POST /reset restores exact seeded count
	resp, err = http.Post(adminSrv.URL+"/reset", "application/json", nil)
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("POST /reset failed: err=%v status=%v", err, resp.StatusCode)
	}
	resp.Body.Close()

	resp, err = http.Get(apiSrv.URL + "/shipments?limit=1")
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("GET /shipments after reset failed: err=%v status=%v", err, resp.StatusCode)
	}
	var after struct {
		Total int `json:"total"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&after)
	resp.Body.Close()
	if after.Total != seedShipmentCount {
		t.Fatalf("expected %d shipments after reset, got %d", seedShipmentCount, after.Total)
	}
}

func TestParseFaults(t *testing.T) {
	if fc := ParseFaults(""); fc.Enabled("F01") || fc.Raw() != "none" {
		t.Fatalf("expected empty config to disable all")
	}
	if fc := ParseFaults("none"); fc.Enabled("F01") || fc.Raw() != "none" {
		t.Fatalf("expected none config to disable all")
	}
	if fc := ParseFaults("all"); !fc.Enabled("F01") || !fc.Enabled("F06") || !fc.Enabled("F13") || fc.Raw() != "all" {
		t.Fatalf("expected all config to enable all")
	}
	fc := ParseFaults("F01, f04")
	if !fc.Enabled("F01") || !fc.Enabled("F04") || fc.Enabled("F02") {
		t.Fatalf("unexpected selective config behavior: %s", fc.Raw())
	}
}

func TestValidationLimits(t *testing.T) {
	_, apiSrv, adminSrv := newTestService(t)

	// Pickup note > 500 chars
	pBody := fmt.Sprintf(`{"depot_id":"dep-ber-01","pickup_date":"2026-12-31","window_start":"09:00","window_end":"12:00","note":%q}`, strings.Repeat("a", 501))
	resp, err := http.Post(apiSrv.URL+"/pickups", "application/json", bytes.NewBufferString(pBody))
	if err != nil || resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for oversized pickup note, got err=%v status=%v", err, resp.StatusCode)
	}
	resp.Body.Close()

	// Event note > 256 chars
	evBody := fmt.Sprintf(`{"event_type":"picked_up","depot_id":"dep-ber-01","note":%q}`, strings.Repeat("b", 257))
	resp, err = http.Post(apiSrv.URL+"/shipments/shp-0001/events", "application/json", bytes.NewBufferString(evBody))
	if err != nil || resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for oversized event note, got err=%v status=%v", err, resp.StatusCode)
	}
	resp.Body.Close()

	// Events limit > 100
	resp, err = http.Get(apiSrv.URL + "/shipments/shp-0001/events?limit=500")
	if err != nil || resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for oversized events limit, got err=%v status=%v", err, resp.StatusCode)
	}
	resp.Body.Close()

	// Reset completes quickly
	start := time.Now()
	resp, err = http.Post(adminSrv.URL+"/reset", "application/json", nil)
	elapsed := time.Since(start)
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("reset failed: err=%v status=%v", err, resp.StatusCode)
	}
	resp.Body.Close()
	if elapsed > time.Second {
		t.Fatalf("reset took too long: %v", elapsed)
	}
}

func TestOpenAPIResponseShapes(t *testing.T) {
	_, apiSrv, _ := newTestService(t)

	checkKeys := func(path string, required []string) {
		t.Helper()
		resp, err := http.Get(apiSrv.URL + path)
		if err != nil || resp.StatusCode != http.StatusOK {
			t.Fatalf("GET %s failed: err=%v status=%v", path, err, resp.StatusCode)
		}
		defer resp.Body.Close()
		var obj map[string]any
		if err := json.NewDecoder(resp.Body).Decode(&obj); err != nil {
			t.Fatalf("GET %s invalid json: %v", path, err)
		}
		for _, k := range required {
			if _, ok := obj[k]; !ok {
				t.Fatalf("GET %s missing key %q", path, k)
			}
		}
	}

	checkKeys("/depots", []string{"items"})
	checkKeys("/shipments?limit=2", []string{"items", "total", "limit", "offset"})
	checkKeys("/shipments/shp-0001", []string{"id", "depot_id", "destination_zone", "service_level", "status", "total_weight_kg", "parcel_count", "instructions", "created_at", "parcels"})
	checkKeys("/shipments/shp-0001/events", []string{"items", "total", "limit", "offset"})
	checkKeys("/reports/daily?from=2026-12-01&to=2026-12-07&interval_minutes=60", []string{"from", "to", "interval_minutes", "total_shipments", "buckets"})
}

func TestConcurrentWritesClean(t *testing.T) {
	runBurst := func(t *testing.T, label, url, body string, n int) {
		t.Helper()
		statuses := make([]int, n)
		errs := make([]error, n)
		var wg sync.WaitGroup
		start := make(chan struct{})
		for i := 0; i < n; i++ {
			wg.Add(1)
			go func(idx int) {
				defer wg.Done()
				<-start
				resp, err := http.Post(url, "application/json", bytes.NewBufferString(body))
				if err != nil {
					errs[idx] = err
					return
				}
				statuses[idx] = resp.StatusCode
				resp.Body.Close()
			}(i)
		}
		close(start)
		wg.Wait()
		for i := 0; i < n; i++ {
			if errs[i] != nil || statuses[i] != http.StatusCreated {
				t.Fatalf("%s[%d] failed: status=%d err=%v", label, i, statuses[i], errs[i])
			}
		}
	}

	shipmentBody := `{"depot_id":"dep-ber-01","destination_zone":"DE-BY","service_level":"standard","parcels":[{"weight_kg":2.5,"length_cm":30,"width_cm":20,"height_cm":15}]}`
	pickupBody := `{"depot_id":"dep-ber-01","pickup_date":"2026-12-31","window_start":"09:00","window_end":"12:00","note":"Gate 1"}`
	eventBody := `{"event_type":"picked_up","depot_id":"dep-ber-01","note":"Scanned"}`

	// FAULTS=none: all write endpoints must succeed cleanly under concurrency.
	_, apiSrv, _ := newTestService(t)
	runBurst(t, "none POST /shipments", apiSrv.URL+"/shipments", shipmentBody, 25)
	runBurst(t, "none POST /pickups", apiSrv.URL+"/pickups", pickupBody, 25)
	runBurst(t, "none POST /shipments/shp-0001/events", apiSrv.URL+"/shipments/shp-0001/events", eventBody, 25)
	runBurst(t, "none POST /manifests", apiSrv.URL+"/manifests", `{"depot_id":"dep-ber-01","manifest_date":"2026-12-31","batch_code":"conc-01","shipment_ids":["shp-0001","shp-0002"]}`, 25)

	// Alternating A->B and B->A transfers must not deadlock when F10 is disabled.
	{
		n := 24
		statuses := make([]int, n)
		errs := make([]error, n)
		var wg sync.WaitGroup
		start := make(chan struct{})
		for i := 0; i < n; i++ {
			wg.Add(1)
			body := `{"from_depot_id":"dep-ber-01","to_depot_id":"dep-mun-01","shipment_count":3}`
			if i%2 == 1 {
				body = `{"from_depot_id":"dep-mun-01","to_depot_id":"dep-ber-01","shipment_count":3}`
			}
			go func(idx int, b string) {
				defer wg.Done()
				<-start
				resp, err := http.Post(apiSrv.URL+"/transfers", "application/json", bytes.NewBufferString(b))
				if err != nil {
					errs[idx] = err
					return
				}
				statuses[idx] = resp.StatusCode
				resp.Body.Close()
			}(i, body)
		}
		close(start)
		wg.Wait()
		for i := 0; i < n; i++ {
			if errs[i] != nil || statuses[i] != http.StatusCreated {
				t.Fatalf("none POST /transfers[%d] failed: status=%d err=%v", i, statuses[i], errs[i])
			}
		}
	}

	// FAULTS=all: concurrent 1-parcel POST /shipments must still return 201 for all requests.
	store, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	svcAll := NewService(store, ParseFaults("all"))
	apiAll := httptest.NewServer(svcAll.APIHandler())
	t.Cleanup(apiAll.Close)
	runBurst(t, "all POST /shipments", apiAll.URL+"/shipments", shipmentBody, 25)
}

func TestNewEndpointsCleanWhenDisabled(t *testing.T) {
	_, apiSrv, _ := newTestService(t)

	// Tiny economy quote -> 200
	resp, err := http.Post(apiSrv.URL+"/quotes", "application/json", bytes.NewBufferString(`{"destination_zones":["DE-BE"],"service_level":"economy","parcels":[{"weight_kg":0.2,"length_cm":10,"width_cm":10,"height_cm":5}]}`))
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("small economy quote failed: status=%v err=%v", resp.StatusCode, err)
	}
	resp.Body.Close()

	// Create -> transit event -> cancel -> 200
	resp, err = http.Post(apiSrv.URL+"/shipments", "application/json", bytes.NewBufferString(`{"depot_id":"dep-ber-01","destination_zone":"DE-BY","service_level":"standard","parcels":[{"weight_kg":2.5,"length_cm":30,"width_cm":20,"height_cm":15}]}`))
	if err != nil || resp.StatusCode != 201 {
		t.Fatalf("create shipment failed: status=%v err=%v", resp.StatusCode, err)
	}
	var created struct {
		ID string `json:"id"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&created)
	resp.Body.Close()

	resp, err = http.Post(apiSrv.URL+"/shipments/"+created.ID+"/events", "application/json", bytes.NewBufferString(`{"event_type":"picked_up","depot_id":"dep-ber-01","note":"Scanned"}`))
	if err != nil || resp.StatusCode != 201 {
		t.Fatalf("picked_up event failed: status=%v err=%v", resp.StatusCode, err)
	}
	resp.Body.Close()

	resp, err = http.Post(apiSrv.URL+"/shipments/"+created.ID+"/cancel", "application/json", bytes.NewBufferString(`{"reason":"Changed mind"}`))
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("cancel in_transit shipment failed: status=%v err=%v", resp.StatusCode, err)
	}
	resp.Body.Close()

	// Glob pattern with repeated wildcards stays fast (linear matcher)
	start := time.Now()
	resp, err = http.Get(apiSrv.URL + "/shipments?instructions_pattern=" + strings.Repeat("*?", 12) + "z")
	if err != nil || resp.StatusCode != 200 || time.Since(start) > time.Second {
		t.Fatalf("glob query failed or slow: status=%v err=%v elapsed=%v", resp.StatusCode, err, time.Since(start))
	}
	resp.Body.Close()

	// Manifest with > 100 shipment_ids returns 400 when disabled
	ids := make([]string, 101)
	for i := range ids {
		ids[i] = `"shp-0001"`
	}
	body := `{"depot_id":"dep-ber-01","manifest_date":"2026-12-31","batch_code":"big-01","shipment_ids":[` + strings.Join(ids, ",") + `]}`
	resp, err = http.Post(apiSrv.URL+"/manifests", "application/json", bytes.NewBufferString(body))
	if err != nil || resp.StatusCode != 400 {
		t.Fatalf("expected 400 for >100 shipment_ids, got status=%v err=%v", resp.StatusCode, err)
	}
	resp.Body.Close()
}
