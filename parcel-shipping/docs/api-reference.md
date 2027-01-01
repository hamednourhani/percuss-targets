# API Reference

The authoritative machine-readable contract is embedded at `internal/service/openapi.json` and served live at:

```text
GET http://127.0.0.1:8080/openapi.json
```

This document summarizes the endpoints, conventions, and schema maintenance workflow.

## Endpoints

### Public API (`:8080`)

| Method | Path | Success | Summary |
|---|---|---|---|
| `GET` | `/openapi.json` | `200` | Embedded OpenAPI 3.0.3 schema |
| `POST` | `/shipments` | `201` | Create a shipment with one or more parcels |
| `GET` | `/shipments` | `200` | List shipments with filters (`status`, `depot_id`, `min_weight_kg`, `instructions_pattern`), sorting, and pagination |
| `GET` | `/shipments/{id}` | `200` | Get shipment details including `parcels` |
| `POST` | `/shipments/{id}/cancel` | `200` | Cancel a shipment that has not been delivered or already cancelled |
| `POST` | `/shipments/{id}/events` | `201` | Record a tracking event for a shipment |
| `GET` | `/shipments/{id}/events` | `200` | List tracking events for a shipment |
| `POST` | `/quotes` | `200` | Calculate shipping quotes across destination zones |
| `POST` | `/pickups` | `201` | Schedule a pickup window at a depot |
| `POST` | `/transfers` | `201` | Schedule a depot-to-depot shipment transfer |
| `POST` | `/manifests` | `201` | Generate a dispatch manifest for a batch of shipments |
| `GET` | `/depots` | `200` | List available shipping depots |
| `GET` | `/reports/daily` | `200` | Retrieve time-bucketed shipment summary report |

### Admin Server (`:8081`)

Not included in `openapi.json`:

| Method | Path | Success | Summary |
|---|---|---|---|
| `POST` | `/reset` | `200` | Restore seeded database and clear in-memory state |
| `GET` | `/health` | `200` | Ping active database (`503` if unavailable) |

## Enums

- **`ShipmentStatus`**: `created`, `in_transit`, `delivered`, `cancelled`
- **`ServiceLevel`**: `standard`, `express`, `economy`
- **`Zone`**: `DE-BE`, `DE-BY`, `DE-HH`, `DE-HE`, `DE-NW`, `DE-BW`, `DE-SN`, `DE-NI`, `EU-FR`, `EU-NL`, `EU-AT`, `EU-PL`
- **`EventType`**: `label_created`, `picked_up`, `arrived_at_depot`, `departed_depot`, `out_for_delivery`, `delivered`, `exception`
- **`sort_by`** (`GET /shipments`): `created_at_desc` (default), `created_at_asc`, `weight_desc`, `weight_asc`

## Response Wrappers & Pagination

- List endpoints (`GET /shipments`, `GET /shipments/{id}/events`) return:
  `{"items": [...], "total": <int>, "limit": <int>, "offset": <int>}`
- `GET /depots` returns `{"items": [...]}`.
- `POST /quotes` returns `{"currency": "EUR", "quotes": [...], "total_eur": <number>}`.
- `GET /reports/daily` returns `{"from": ..., "to": ..., "interval_minutes": ..., "total_shipments": ..., "buckets": [...]}` (plus `"depot_id"` when filtered).
- Error responses use `{"error": "<message>"}`.

## Status Codes

- `200 OK` / `201 Created` - successful read or creation.
- `400 Bad Request` - invalid JSON, unknown fields, trailing data, or validation failure.
- `404 Not Found` - referenced `depot_id` or shipment `id` does not exist.
- `409 Conflict` - shipment cannot be cancelled in its current status.
- `413 Payload Too Large` - request body exceeds `5 MB`.
- `500 Internal Server Error` / `503 Service Unavailable` - server or database error.

## Keeping `openapi.json` Accurate

When updating any handler or DTO in `internal/service/handlers.go`, update `internal/service/openapi.json` in the same change so wrapper objects, required fields, and enums match live seeded `GET` responses, then run `go test -v ./...`.
