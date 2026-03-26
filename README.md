# Bus Seat Booking Design

## Problem

When many users try to book the same bus seat simultaneously, we need to prevent double-booking without creating complex sync issues between layers.

---

## Core Principle

> **Redis = speed layer (UX only). DB = single source of truth.**
> 

The DB seat status has only two states:

```
available  ──(payment confirmed)──►  sold
```

There is **no** `reserved` state in the DB. The "someone is currently paying" phase lives exclusively in Redis.

---

## Data Model

### DB: `seats` table

| column | type | notes |
| --- | --- | --- |
| id | uuid |  |
| trip_id | uuid |  |
| status | enum | `'available'` or `'sold'` only |
| user_id | uuid/null | populated on `sold` |

### Redis: one KEY per SEAT

```
Key:    reserved:trip:{trip_id}:seat:{seat_id}
Type:   string
Value:  user_id
TTL:    300 seconds (5 minutes)
```

Redis stores the seat IDs and the own user_ids that are currently being held at the payment page. Nothing else.

---

## Flow

### 1. Load available seats (seat map)

[Compute ON READ vs ON WRITE](https://www.notion.so/Compute-ON-READ-vs-ON-WRITE-327f7d0bf7658008b8fefb18fb67acb5?pvs=21)

**Cache staleness trade-off**

In high read-traffic ticket booking systems, real-time seat maps provide less value than they appear to. Consider the actual user journey:

1. User opens the seat map — sees a snapshot at time T
2. User spends 10–60s deciding which seat to pick
3. User clicks a seat — the map they’re looking at is already stale

A seat that was available at step 1 may be gone by step 3 regardless of how fresh the map was. The system handles this correctly at the reserve step (Redis `SET NX`). A 3-second staleness window is therefore indistinguishable from the natural decision latency — users do not refresh the seat map frequently enough for sub-second freshness to affect the booking outcome.

The trade-off: accept up to 3s of map staleness in exchange for collapsing potentially thousands of concurrent reads into a single DB query per trip.

There is intentionally **no cache invalidation on confirm**. When a seat is sold, the cache will reflect it within 3 seconds on the next natural expiry. Forcing immediate invalidation would eliminate the protection singleflight provides under peak load.

**Strategy**

Compute on read + 3s cache + SingleFlight

**Cache key**

```go
Key:  seatmap:trip:{trip_id}
Type: string (JSON blob)
TTL:  3 seconds
```

**Reservation key**

```go
Key:   reserved:trip:{trip_id}:seat:{seat_id}
Type:  string
Value: user_id
TTL:   300 seconds
```

**Flow summary**

```go
Request
   │
   ├─ Redis GET seatmap:trip:X ──hit──► return
   │
  miss
   │
   └─ singleflight.Do
           │
           ├─ DB: SELECT available seats
           ├─ Redis pipeline: GET reserved:trip:X:seat:* for each seat
           ├─ merge: keep seats where key = nil
           ├─ SET seatmap:trip:X EX 3
           └─ return → shared with all waiters
```

**Key properties**

- At most 1 DB query + 1 Redis pipeline per 3s per trip
- A seat is considered reserved if `reserved:trip:{trip_id}:seat:{seat_id}` exists
- A seat is considered available if that key returns nil
- Reservation keys expire naturally at 300s — no manual cleanup
- Seat map cache expires at 3s — auto-refreshes on next miss

The DB is always queried first. Redis only tells us which seats to hide temporarily.

### 2. Soft reserve (user clicks a seat and go to the payment page)

**Algorithm**

```go
1. SET reserved:trip:{trip_id}:seat:{seat_id} {user_id} NX EX 300
   - OK      → seat held, proceed to payment page
   - nil     → seat already reserved by someone else, return error
   - timeout → Redis down, skip soft reserve, proceed to payment page anyway
```

**Key properties**

- `SET NX EX` is atomic — no race condition possible
- Redis down = degrade gracefully, DB is still the hard gate at payment
- TTL expires naturally — no cleanup needed if user abandons payment
- user_id stored in value — used later to verify ownership at confirm step

### 3. Hard confirm (user completes payment)

**Algorithm**

```go
1. Redis GET reserved:trip:{trip_id}:seat:{seat_id}
   - same user      → proceed
   - nil            → proceed (Redis was down at reserve time)
   - different user → return error "seat not yours"
   - Redis down     → skip ownership check, proceed

2. DB: SELECT FOR UPDATE — verify seat still 'available'
   - not found → return error "seat no longer available, you will not be charged"
   - found     → proceed

3. Call payment gateway
   - failed  → return error "payment failed"
   - success → proceed

4. DB: UPDATE seats SET status = 'sold'

5. Return "booking confirmed"
```

**Key properties**

- nil key = Redis was down at reserve time, DB is the sole gate
- Only rejected if another user's ID is found on the key
- User never charged before seat availability is confirmed
- `SELECT FOR UPDATE` is always the correctness gate regardless of Redis state

---

## Redis Crash Handling

Redis is **optional infrastructure**. If it goes down:

1. The soft reserve step is skipped (catch the exception, log, continue).
2. The user goes directly to the payment page.
3. `SELECT FOR UPDATE` in the DB still prevents double booking.

**Result:** Two users may both reach the payment page for the same seat. The DB lets only one through. The other receives a "seat no longer available" error at checkout.

This is a **UX degradation**, not a correctness failure. The system never double-books.

| Redis state | Behavior |
| --- | --- |
| Healthy | Seat hidden immediately on click, 5-min hold timer shown |
| Down | No hold shown, race to payment page, DB resolves conflict |

For production, use **Redis Sentinel** or **Redis Cluster** to make crashes rare.

---