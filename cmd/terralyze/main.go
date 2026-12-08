package main

import (
	"log"
	"net/http"
	"os"
	"time"

	"github.com/epif4nov/terralyze/backend/api"
)

func main() {
	addr := os.Getenv("TERRALYZE_ADDR")
	if addr == "" {
		addr = "127.0.0.1:8080"
	}
	server := http.Server{
		Addr:              addr,
		Handler:           withWeb(api.NewHandler()),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       2 * time.Minute,
		WriteTimeout:      2 * time.Minute,
		IdleTimeout:       time.Minute,
	}
	log.Printf("Сервер TerraLyze слушает %s", server.Addr)
	log.Fatal(server.ListenAndServe())
}
