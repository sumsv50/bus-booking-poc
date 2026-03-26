package booking

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"
)

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

// GET /trips/{tripID}/seats
func (s *Server) handleGetSeatMap(w http.ResponseWriter, r *http.Request) {
	tripID := chi.URLParam(r, "tripID")

	seats, err := s.store.GetSeatMap(r.Context(), tripID)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, seats)
}

// POST /trips/{tripID}/seats/{seatID}/reserve
// Body: {"user_id": "<uuid>"}
func (s *Server) handleReserveSeat(w http.ResponseWriter, r *http.Request) {
	tripID := chi.URLParam(r, "tripID")
	seatID := chi.URLParam(r, "seatID")

	var req struct {
		UserID string `json:"user_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.UserID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "user_id required"})
		return
	}

	if err := s.store.SoftReserve(r.Context(), tripID, seatID, req.UserID); err != nil {
		if errors.Is(err, ErrSeatNotYours) {
			writeJSON(w, http.StatusConflict, map[string]string{"error": "seat already reserved by another user"})
			return
		}
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"status":  "reserved",
		"message": "Seat held for 5 minutes. Complete payment before timer expires.",
	})
}

// POST /trips/{tripID}/seats/{seatID}/confirm
// Body: {"user_id": "<uuid>"}
func (s *Server) handleConfirmBooking(w http.ResponseWriter, r *http.Request) {
	tripID := chi.URLParam(r, "tripID")
	seatID := chi.URLParam(r, "seatID")

	var req struct {
		UserID string `json:"user_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.UserID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "user_id required"})
		return
	}

	err := s.store.ConfirmBooking(r.Context(), tripID, seatID, req.UserID)
	switch {
	case errors.Is(err, ErrSeatNotYours):
		writeJSON(w, http.StatusForbidden, map[string]string{"error": err.Error()})
	case errors.Is(err, ErrSeatNotAvailable):
		writeJSON(w, http.StatusConflict, map[string]string{"error": "seat no longer available, you will not be charged"})
	case errors.Is(err, ErrSeatNotFound):
		writeJSON(w, http.StatusNotFound, map[string]string{"error": err.Error()})
	case err != nil:
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
	default:
		writeJSON(w, http.StatusOK, map[string]string{
			"status":  "confirmed",
			"message": "Booking confirmed!",
		})
	}
}
