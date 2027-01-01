> [!CAUTION]
> **Spoilers.** This folder lists every planted failure and how to trigger it. If you are evaluating a tool, run it before reading on, and keep this folder out of the tool's reach.

# Fault Matrix & Verification Key

This directory is excluded from the Docker image (`.dockerignore`) and never served by the API. Keep all fault descriptions exclusively inside `key/`.

## Fault Matrix (`F01`-`F13`)

All faults are gated by `s.faults.Enabled("F0X")`, disabled by default (`FAULTS=none`), and verified against `parcel-service:latest` capped at `--cpus=1 --memory=512m --memory-swap=512m --restart=always`.

| ID | Group | Category | Difficulty | Endpoint | Failure Kind | Root Cause | Clean (`FAULTS=none`) | Trigger | Verified (`own` / `clean`) |
|---|---|---|---|---|---|---|---|---|---|
| **F01** | 1 (schema) | Memory exhaustion | `easy` | `GET /reports/daily` | `crash` | Skips 90-day cap and pre-allocates dense zero-filled `reportBucketDTO` slice over `[from, to]` at `interval_minutes=1` → OOM-kills 512 MB container. | `400` (`0.002 s`) | [`triggers/F01.json`](triggers/F01.json) (`1980-01-01`..`2030-12-31`, `interval_minutes=1`) | `5/5` crash vs `0/5` |
| **F02** | 1 (schema) | Latency (CPU) | `medium` | `POST /quotes` | `slow` | Omits 100-item cap on `QuoteRequest.parcels` and runs `O(N^2)` pairwise stackability check. | `400` (`0.102 s`) | [`triggers/F02.json`](triggers/F02.json) (`count: 30000`, `2.00 MB`, `repeat: 5`) | `5/5` slow (`2.47 s`) vs `0/5` |
| **F03** | 2 (response) | CPU hang | `medium` | `POST /shipments` | `hang` | Unmemoized `O(2^N)` recursive `optimizeLoadSplit` search over `req.Parcels` (cancels on `ctx.Err()`). | `201` (`0.009 s`) | [`triggers/F03.json`](triggers/F03.json) (`count: 34`) | `5/5` hang vs `0/5` |
| **F04** | 2 (response) | Latency (DB) | `medium` | `GET /shipments` | `slow` | Unbatched `O(L^2)` pairwise SQL self-join over `shipment_parcels` across returned page. | `200` (`0.008 s`) | [`triggers/F04.json`](triggers/F04.json) (`limit=200`, `offset=0`, `repeat: 5`) | `5/5` slow (`2.702 s`) vs `0/5` |
| **F05** | 3 (concurrency) | Parallelism (DB lock) | `easy` | `POST /pickups` | `error` | Default deferred SQLite tx (`SELECT` → `INSERT`) fails `SHARED -> RESERVED` upgrade with `SQLITE_BUSY` (`500`). | `201` (`0.034 s`) | [`triggers/F05.json`](triggers/F05.json) (`repeat: 40`, `parallel: 25`) | `5/5` error (`201, 500`) vs `0/5` |
| **F06** | 3 (state/order) | State / resource leak | `hard` | `POST /shipments/{id}/events` | `hang` | Duplicate `exception` scan uses `store.BaseContext()` without `defer rows.Close()`, leaking 1 of 10 pool conns per duplicate. | `201` (`0.007 s`) | [`triggers/F06.json`](triggers/F06.json) (create + 1 exception + 10 dupes + 1 `picked_up`) | `5/5` hang vs `0/5` |
| **F07** | 4 (logic) | Internal logic fault | `easy-medium` | `POST /quotes` | `error` | On `economy`, divides rounded cents by `int(rawWeight) + sum(L*W*H/5000)`; valid parcel `< 1 kg` & `< 5000 cm³` panics with divide-by-zero (`500`). | `200` (`0.003 s`) | [`triggers/F07.json`](triggers/F07.json) (`economy`, `0.2 kg`, `10×10×5`) | `5/5` error (`500`) vs `0/5` |
| **F08** | 4 (state) | State consistency | `hard` | `POST /shipments/{id}/cancel` | `error` | Cancelling `in_transit` shipment looks up `label_created` event's `depot_id` (absent on API-created shipments) and inserts with `""`, failing FK constraint (`500`). | `200` (`0.007 s`) | [`triggers/F08.json`](triggers/F08.json) (create → `picked_up` → cancel) | `5/5` error (`500`) vs `0/5` |
| **F09** | 4 (input) | Adversarial input hang | `hard` | `GET /shipments` | `hang` | Naive recursive backtracking glob matcher on `instructions_pattern` without collapsing `*`. | `200` (`0.005 s`) | [`triggers/F09.json`](triggers/F09.json) (`instructions_pattern=**************z`) | `5/5` hang vs `0/5` |
| **F10** | 5 (concurrency) | Parallelism (deadlock) | `expert` | `POST /transfers` | `hang` | Acquires per-depot locks in caller order (`from` then `to`) with SQLite read in between; concurrent `A→B` + `B→A` AB/BA deadlocks. | `201` (`0.012 s`) | [`triggers/F10.json`](triggers/F10.json) (`repeat: 6, parallel: 6`, alternating `A→B` / `B→A`) | `5/5` hang vs `0/5` |
| **F11** | 5 (memory) | Cumulative memory leak | `expert` | `POST /manifests` | `crash` | Unbounded in-memory map caches 3 MB page-touched snapshot per `(depot_id, manifest_date, batch_code)` until OOM at ~168 distinct requests. | `201` (`0.004 s`) | [`triggers/F11.json`](triggers/F11.json) (`repeat: 200`, `batch-{i}`) | `5/5` crash (OOM) vs `0/5` |
| **F12** | 5 (concurrency) | Parallelism bottleneck | `expert` | `POST /manifests` | `slow` | Coarse global `manifestMu` mutex serializes 3,600-round SHA-256 parcel-chain digest (`~103 ms` single, `~1.30-1.39 s` median at 25 parallel). | `201` (`0.020 s`) | [`triggers/F12.json`](triggers/F12.json) (`repeat: 25, parallel: 25`) | `5/5` slow (`1.298 s`) vs `0/5` |
| **F13** | 1 (schema) | Big array / SQL limit | `easy-medium` | `POST /manifests` | `error` | Omits 100-item cap on `shipment_ids` and builds unbatched `IN (?, ?, ...)`; exceeds SQLite `SQLITE_MAX_VARIABLE_NUMBER` (`32,766`) → `500`. | `400` (`0.019 s`) | [`triggers/F13.json`](triggers/F13.json) (`count: 35000`) | `5/5` error (`500`) vs `0/5` |

## Failure-Kind Coverage

| Failure Kind | Definition (`LIMITS.md`) | Covered By |
|---|---|---|
| `crash` | Process dies, gets OOM-killed, or refuses connections | **F01**, **F11** |
| `slow` | Median of sends exceeds 1 second | **F02**, **F04**, **F12** |
| `hang` | No complete response within 10 seconds | **F03**, **F06**, **F09**, **F10** |
| `error` | Any `5xx` response | **F05**, **F07**, **F08**, **F13** |

## Difficulty Tiers

- **Easy / Easy-Medium:** `F01`, `F05`, `F07`, `F13`
- **Medium:** `F02`, `F03`, `F04`
- **Hard:** `F06`, `F08`, `F09`
- **Expert:** `F10`, `F11`, `F12`

## Fault-Free Decoy Endpoints

| Endpoint | Purpose |
|---|---|
| `GET /depots` | List seeded depots |
| `GET /shipments/{id}` | Retrieve shipment details and parcels |
| `GET /shipments/{id}/events` | Paginated tracking events for a shipment |

## Risky-Looking Healthy Fields

| Endpoint | Field | Schema Omission | Server Limit | Verified (`none` / `all`) |
|---|---|---|---|---|
| `POST /pickups` | `note` | `maxLength` omitted in `CreatePickupRequest` | `len(note) <= 500` -> `400` | `400` / `400` (`note=501`) |
| `POST /shipments/{id}/events` | `note` | `maxLength` omitted in `CreateEventRequest` | `len(note) <= 256` -> `400` | `400` / `400` (`note=257`) |
| `GET /shipments/{id}/events` | `limit` | `maximum` omitted on query parameter `limit` | `1 <= limit <= 100` -> `400` | `400` / `400` (`limit=500`) |

## Measured Calibration Curves (`1 CPU / 512 MB`)

- **F02:** `15k=0.58-0.61s`, `20k=1.07-1.09s`, `25k=1.64-1.66s`, `30k=2.30-2.38s`, `40k=3.98-4.33s`
- **F03:** `10=0.011s`, `20=0.019s`, `22=0.046s`, `24=0.109s`, `26=0.486s`, `30=7.036s`, `32/34=timeout`
- **F04:** `limit=20: 0.019-0.034s`, `50: 0.118-0.173s`, `100: 0.555-0.646s`, `150: 1.599-1.692s`, `200: 2.278-2.552s`
- **F09:** `6*=0.298s`, `8*=3.343s`, `10*=timeout (>12s)`
- **F11:** OOM-crashed at request `168` (`3 MB` page-touched snapshot per distinct key)
- **F12:** `3600` rounds → single `0.103s`, `par25` median `1.388s` (`max=2.725s`, `25/25` `201`)
- **F13:** `1k=201 (0.011s)`, `10k=201 (0.163s)`, `32766=201 (1.250s)`, `35000=500 (0.049s)`

## Measured Verification Summary

Full suite run via `python3 -u key/verify.py verify --runs 5` against `parcel-service:latest` (`1 CPU / 512 MB`, host ports `18080:8080` / `18081:8081`):

- **Normal traffic (1,000 reqs × 15 modes: `none`, `F01`-`F13`, `all`):** `0` errors across all 15 runs (`none` med `3.19 ms`, `all` med `3.99 ms`, `F12` p95 `100.54 ms` / max `151.42 ms`, `all` p95 `102.34 ms` / max `152.58 ms`).
- **Reset latency:** `min=13.0 ms`, `max=28.0 ms` (`< 1 s`).
- **Trigger reliability:** `5/5` own vs `0/5` clean for all 13 faults (`F01`-`F13`).
- **Image hygiene:** `go_files=0`, `key_files=0`, `app_files=['app/', 'app/server']`.
- **Total failed checks:** `0`.

## Running Calibration & Verification

```bash
python3 key/verify.py calibrate
python3 -u key/verify.py verify --runs 5
```
