package main

import (
	"database/sql"
	"fmt"
	"log"
	"net/http"
	"os"

	"bus-booking-poc/internal/booking"

	_ "github.com/lib/pq"
	"github.com/redis/go-redis/v9"
)

func main() {
	dbURL := getEnv("DATABASE_URL", "postgres://postgres:postgres@localhost:5432/busdb?sslmode=disable")
	db, err := sql.Open("postgres", dbURL)
	if err != nil {
		log.Fatal("db open:", err)
	}
	if err := db.Ping(); err != nil {
		log.Fatalf("db ping failed (is postgres running?): %v", err)
	}

	redisURL := getEnv("REDIS_URL", "redis://localhost:6379")
	opts, err := redis.ParseURL(redisURL)
	if err != nil {
		log.Fatal("redis url parse:", err)
	}
	rdb := redis.NewClient(opts)

	srv := booking.NewServer(db, rdb)

	addr := getEnv("ADDR", ":8080")
	fmt.Printf("Server listening on %s\n", addr)
	log.Fatal(http.ListenAndServe(addr, srv.Handler()))
}

func getEnv(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}
