// Program entry point: assembly and startup only, no business logic.
package main

import (
	"log"
	"net/http"

	"github.com/ravenmk2/frt-simulator/internal/server"
	"github.com/ravenmk2/frt-simulator/internal/store"
)

var version = "dev" // default when not injected; release builds inject via -ldflags "-X main.version="

func main() {
	db, err := store.Open(store.DefaultDSN)
	if err != nil {
		log.Fatal(err)
	}
	defer db.Close()

	handler := server.New(db)
	log.Printf("listening on :8080 (version %s)", version)
	log.Fatal(http.ListenAndServe(":8080", handler))
}
