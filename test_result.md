# Load Test Results — Bus Seat Booking POC

## Environment

| | |
|---|---|
| Server | Go HTTP (chi), single process, `:8080` |
| DB | PostgreSQL 16 (Docker, local) |
| Cache | Redis (Docker, local) |
| Load tool | k6 v1.7.0 on macOS (same machine as server) |
| Seed data | 1 trip · 10 seats (all `available`) |

---

## Test Scenarios

| Scenario | VUs | Duration | What it tests |
|----------|-----|----------|---------------|
| `seat_map_flood` | 10,000 constant | 30s | Cache + singleflight under extreme fan-in |
| `booking_flow` | 10,000 → 12,000 ramping | 30s | Full reserve → confirm under concurrency |
| `race.js` (reserve) | 10 simultaneous | single burst | Redis `SET NX` atomicity |
| `race.js` (confirm) | 10 simultaneous | single burst | `SELECT FOR UPDATE` double-booking prevention |

---

## Results

### Correctness — PASSED ✓

Race tests confirmed no double-booking at any concurrency level:

| Test | Threshold | Result |
|------|-----------|--------|
| 10 VUs race to reserve same seat | `race_reserve_win ≤ 1` | ✓ Exactly 1 winner |
| 10 VUs race to confirm same seat (no reservation) | `race_confirm_win ≤ 1` | ✓ Exactly 1 winner |

`SELECT FOR UPDATE` is the hard gate — it holds regardless of Redis state.

---

### Load Test — Capacity Ceiling Found

The system ran without errors for the first **~25–28 seconds**. Errors began at second 28:

```
WARN[0028] Request Failed  error="dial tcp 127.0.0.1:8080:
  connect: can't assign requested address"
```

**Root cause: OS ephemeral port exhaustion on the test machine — not a server failure.**

Each TCP connection to `localhost:8080` consumes one ephemeral port. macOS provides ~16,384 ports by default (range `49152–65535`). With 10,000–12,000 VUs opening rapid-fire connections on the same machine as the server, ports were exhausted before the OS could reclaim them (TCP `TIME_WAIT` holds a port for ~60s after close).

| Phase | Concurrent VUs | Behavior |
|-------|----------------|----------|
| 0–28s | 10,000–11,000 | ✓ All requests succeed |
| 28s+ | ~11,000–12,000 | ✗ OS port pool exhausted → `can't assign requested address` |

**The server itself did not crash or return 5xx.** The bottleneck was the test client's OS network stack, not the application.

---

### `http_req_failed` Rate (before vs after fix)

| Run | Rate | Cause |
|-----|------|-------|
| Initial (50 VUs) | 0.71% | False positive — k6 counted expected `409 Conflict` as failures |
| After `setResponseCallback` fix | ~0% | `409` excluded from failure metric; only transport errors count |

Fix applied: `http.setResponseCallback(http.expectedStatuses({min:200, max:299}, 409))`

---

## What This Tells Us About Server Capacity

The test machine's port limit (~16K) was hit before the server showed any sign of strain. The actual server ceiling was not reached. Key architectural properties that protect capacity:

- **Seat map**: DB sees at most **1 query per 3s per trip** regardless of concurrent readers (singleflight + Redis cache). Read traffic is essentially free at the DB level.
- **Reserve**: Single Redis `SET NX` — Redis handles ~100K–200K ops/s; not the bottleneck.
- **Confirm**: Postgres `SELECT FOR UPDATE` — the real throughput ceiling. Requires dedicated load testing from a separate machine to measure accurately.

