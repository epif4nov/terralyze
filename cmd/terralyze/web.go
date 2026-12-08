package main

import (
	"crypto/subtle"
	"log"
	"net/http"
	"os"
)

func withWeb(apiHandler http.Handler) http.Handler {
	dir := os.Getenv("TERRALYZE_STATIC_DIR")
	if dir == "" {
		return apiHandler
	}

	password := os.Getenv("DEMO_PASSWORD")
	if password == "" {
		log.Fatal("DEMO_PASSWORD is required")
	}

	mux := http.NewServeMux()
	mux.Handle("/api/", apiHandler)
	mux.Handle("/", http.FileServer(http.Dir(dir)))

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/healthz" {
			w.WriteHeader(http.StatusOK)
			return
		}

		user, pass, ok := r.BasicAuth()
		if !ok || user != "demo" ||
			subtle.ConstantTimeCompare([]byte(pass), []byte(password)) != 1 {
			w.Header().Set("WWW-Authenticate", `Basic realm="TerraLyze"`)
			http.Error(w, "Unauthorized", http.StatusUnauthorized)
			return
		}

		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "no-referrer")
		mux.ServeHTTP(w, r)
	})
}
