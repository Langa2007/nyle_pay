// Command server boots the NylePay API.
// This is the Go replacement for NylepayApplication.java (Spring Boot main).
//
// NOTE: Phase 1 of the Java-to-Go conversion. The data layer (models, DTOs,
// config) is fully ported. HTTP routing, services and security middleware
// are being ported in subsequent phases — see README.md for the mapping.
package main

import (
	"log"
	"net/http"

	"github.com/nyle/nylepay/internal/config"
)

func main() {
	cfg := config.Load()

	if cfg.JWTSecret == "" {
		log.Fatal("JWT_SECRET is required")
	}
	if cfg.DatabaseURL == "" {
		log.Fatal("SPRING_DATASOURCE_URL is required")
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"success":true,"message":"nylepay go service is up"}`))
	})

	addr := cfg.Address + ":" + cfg.Port
	log.Printf("nylepay (go) listening on %s", addr)
	if err := http.ListenAndServe(addr, mux); err != nil {
		log.Fatal(err)
	}
}
