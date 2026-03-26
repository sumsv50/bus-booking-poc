package booking

import (
	"database/sql"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/redis/go-redis/v9"
)

type Server struct {
	store *Store
}

func NewServer(db *sql.DB, rdb *redis.Client) *Server {
	return &Server{store: NewStore(db, rdb)}
}

func (s *Server) Handler() http.Handler {
	r := chi.NewRouter()
	r.Use(middleware.Logger)
	r.Use(middleware.Recoverer)

	r.Get("/health", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})

	// Seat map: compute-on-read + 3s cache + singleflight
	r.Get("/trips/{tripID}/seats", s.handleGetSeatMap)

	// Soft reserve: Redis SET NX EX 300 (atomic, 5-min hold)
	r.Post("/trips/{tripID}/seats/{seatID}/reserve", s.handleReserveSeat)

	// Hard confirm: Redis ownership check + SELECT FOR UPDATE + mock payment + UPDATE sold
	r.Post("/trips/{tripID}/seats/{seatID}/confirm", s.handleConfirmBooking)

	return r
}
