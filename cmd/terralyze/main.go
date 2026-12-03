package main

import (
	"log"
	"net/http"
	"time"

	"github.com/epif4nov/terralyze/backend/api"
)

func main() {
	server := http.Server{
		Addr:              "127.0.0.1:8080",
		Handler:           api.NewHandler(),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       2 * time.Minute,
		WriteTimeout:      2 * time.Minute,
		IdleTimeout:       time.Minute,
	}
	log.Printf("Сервер TerraLyze слушает %s", server.Addr)
	log.Fatal(server.ListenAndServe())
}
