# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

## Commands

```bash
# Start dependencies
docker compose up -d

# Run server
go run ./cmd/server

# Build
go build ./...

# Tidy dependencies
go mod tidy
```

Environment variables (defaults shown):
- `DATABASE_URL` — `postgres://postgres:postgres@localhost:5432/busdb?sslmode=disable`
- `REDIS_URL` — `redis://localhost:6379`
- `ADDR` — `:8080`

## Architecture

Three-layer seat booking flow designed to handle high-concurrency seat selection:

1. **Seat map** (`GET /trips/{tripID}/seats`) — compute-on-read with a 3-second Redis cache and `singleflight` to collapse concurrent cache misses into a single DB query per trip. Available seats are cross-checked against Redis reservation keys to reflect real-time holds.

2. **Soft reserve** (`POST /trips/{tripID}/seats/{seatID}/reserve`) — atomic `SET NX EX 300` in Redis; takes the seat off the map for 5 minutes while the user is on the payment page. Degrades gracefully when Redis is down (skips the hold, falls through to the DB gate).

3. **Hard confirm** (`POST /trips/{tripID}/seats/{seatID}/confirm`) — Redis ownership check, then a Postgres `SELECT FOR UPDATE` transaction that is the true correctness gate against double-booking, followed by the mock payment call and `UPDATE seats SET status = 'sold'`.

### Package layout

- `cmd/server/main.go` — wires DB + Redis connections, starts the HTTP server
- `internal/booking/server.go` — `Server` struct, `NewServer`, chi router setup
- `internal/booking/store.go` — all DB and Redis operations; owns error sentinel vars
- `internal/booking/handlers.go` — HTTP handlers as methods on `*Server`

### Data model

Single `seats` table with columns `id UUID`, `trip_id UUID`, `status` (`available`|`sold`), `user_id UUID`. Reservation state lives only in Redis (`reserved:trip:{trip_id}:seat:{seat_id}` → `user_id`), not in the DB.
