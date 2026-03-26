package booking

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"time"

	"github.com/redis/go-redis/v9"
	"golang.org/x/sync/singleflight"
)

var (
	ErrSeatNotYours     = errors.New("seat is reserved by another user")
	ErrSeatNotAvailable = errors.New("seat is no longer available")
	ErrSeatNotFound     = errors.New("seat not found")
)

type Seat struct {
	ID     string  `json:"id"`
	TripID string  `json:"trip_id"`
	Status string  `json:"status"` // "available" | "reserved" | "sold"
	UserID *string `json:"user_id,omitempty"`
}

type Store struct {
	db    *sql.DB
	redis *redis.Client
	sf    singleflight.Group
}

func NewStore(db *sql.DB, rdb *redis.Client) *Store {
	return &Store{db: db, redis: rdb}
}

// GetSeatMap returns all seats for a trip, with Redis reservations merged in.
// Strategy: compute-on-read + 3s cache + singleflight (at most 1 DB query per 3s per trip).
func (s *Store) GetSeatMap(ctx context.Context, tripID string) ([]Seat, error) {
	cacheKey := fmt.Sprintf("seatmap:trip:%s", tripID)

	// 1. Cache hit
	if val, err := s.redis.Get(ctx, cacheKey).Result(); err == nil {
		var seats []Seat
		if json.Unmarshal([]byte(val), &seats) == nil {
			return seats, nil
		}
	}

	// 2. Cache miss → singleflight (collapses concurrent misses into one DB query)
	type result struct{ seats []Seat }

	v, err, _ := s.sf.Do(tripID, func() (interface{}, error) {
		// 2a. DB: all seats for this trip
		rows, err := s.db.QueryContext(ctx,
			`SELECT id, trip_id, status, user_id FROM seats WHERE trip_id = $1 ORDER BY id`,
			tripID,
		)
		if err != nil {
			return nil, err
		}
		defer rows.Close()

		var seats []Seat
		for rows.Next() {
			var seat Seat
			if err := rows.Scan(&seat.ID, &seat.TripID, &seat.Status, &seat.UserID); err != nil {
				return nil, err
			}
			seats = append(seats, seat)
		}
		if seats == nil {
			seats = []Seat{}
		}

		// 2b. Redis pipeline: check reservation keys for all seats
		pipe := s.redis.Pipeline()
		cmds := make([]*redis.StringCmd, len(seats))
		for i, seat := range seats {
			key := fmt.Sprintf("reserved:trip:%s:seat:%s", tripID, seat.ID)
			cmds[i] = pipe.Get(ctx, key)
		}
		pipe.Exec(ctx) // per-command errors handled below

		// 2c. Merge: available in DB + key exists in Redis → "reserved"
		for i := range seats {
			if seats[i].Status == "available" {
				val, err := cmds[i].Result()
				if err == nil && val != "" {
					seats[i].Status = "reserved"
				}
			}
		}

		// 2d. Cache for 3s
		if data, err := json.Marshal(seats); err == nil {
			s.redis.Set(ctx, cacheKey, data, 3*time.Second)
		}

		return result{seats}, nil
	})
	if err != nil {
		return nil, err
	}
	return v.(result).seats, nil
}

// SoftReserve atomically places a 5-minute hold on a seat via Redis SET NX EX.
// If Redis is down, it degrades gracefully — DB remains the hard gate at confirm.
func (s *Store) SoftReserve(ctx context.Context, tripID, seatID, userID string) error {
	key := fmt.Sprintf("reserved:trip:%s:seat:%s", tripID, seatID)

	ok, err := s.redis.SetNX(ctx, key, userID, 5*time.Minute).Result()
	if err != nil {
		// Redis down → skip soft reserve, proceed to payment page anyway
		log.Printf("[warn] Redis down during soft reserve, degrading gracefully: %v", err)
		return nil
	}
	if !ok {
		return ErrSeatNotYours
	}
	return nil
}

// ConfirmBooking is the hard gate:
//  1. Check Redis ownership (skip if Redis is down or key is missing)
//  2. SELECT FOR UPDATE to verify seat is still available
//  3. Mock payment (always succeeds)
//  4. Mark seat as sold
func (s *Store) ConfirmBooking(ctx context.Context, tripID, seatID, userID string) error {
	reserveKey := fmt.Sprintf("reserved:trip:%s:seat:%s", tripID, seatID)

	// Step 1: Redis ownership check
	redisUserID, err := s.redis.Get(ctx, reserveKey).Result()
	switch {
	case err == nil:
		if redisUserID != userID {
			return ErrSeatNotYours
		}
	case errors.Is(err, redis.Nil):
		// Key missing: either TTL expired or Redis was down at reserve time — proceed
	default:
		// Redis down → skip check, DB is the sole gate
		log.Printf("[warn] Redis down during confirm ownership check, skipping: %v", err)
	}

	// Step 2: DB transaction with SELECT FOR UPDATE (correctness gate)
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	var status string
	err = tx.QueryRowContext(ctx,
		`SELECT status FROM seats WHERE id = $1 AND trip_id = $2 FOR UPDATE`,
		seatID, tripID,
	).Scan(&status)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrSeatNotFound
	}
	if err != nil {
		return err
	}
	if status != "available" {
		return ErrSeatNotAvailable
	}

	// Step 3: Mock payment — always succeeds
	log.Printf("[payment] Processing payment for user=%s seat=%s trip=%s ... OK (mocked)", userID, seatID, tripID)

	// Step 4: Mark seat as sold
	if _, err = tx.ExecContext(ctx,
		`UPDATE seats SET status = 'sold', user_id = $1 WHERE id = $2`,
		userID, seatID,
	); err != nil {
		return err
	}

	if err := tx.Commit(); err != nil {
		return err
	}

	// Step 5: Best-effort cleanup of the reservation key
	s.redis.Del(context.Background(), reserveKey)
	return nil
}
