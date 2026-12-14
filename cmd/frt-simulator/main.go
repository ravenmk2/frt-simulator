package main

import (
	"context"
	"flag"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"
	_ "time/tzdata"

	"github.com/gin-gonic/gin"
	"github.com/ravenmk2/frt-simulator/internal/server"
	"github.com/ravenmk2/frt-simulator/internal/store"
)

var version = "dev"

func env(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
func main() {
	addr := flag.String("addr", env("FRT_ADDR", ":8080"), "HTTP listen address")
	root := flag.String("data", env("FRT_DATA", "data"), "persistent data directory")
	limit := flag.String("device-db-limit", env("FRT_DEVICE_DB_LIMIT", strconv.Itoa(store.DefaultDeviceLimit)), "maximum number of open device databases")
	flag.Parse()
	n, err := strconv.Atoi(*limit)
	if err != nil || n < 1 {
		log.Fatal("device-db-limit must be a positive integer")
	}
	if err := run(*addr, *root, n); err != nil {
		log.Fatal(err)
	}
}
func run(addr, root string, limit int) error {
	gin.SetMode(gin.ReleaseMode)
	db, err := store.OpenWithLimit(root, limit)
	if err != nil {
		return err
	}
	defer func() { _ = db.Close() }()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	handler, closeApp, err := server.New(ctx, db)
	if err != nil {
		return err
	}
	defer closeApp()
	httpd := http.Server{Addr: addr, Handler: handler, ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 90 * time.Second}
	result := make(chan error, 1)
	go func() { result <- httpd.ListenAndServe() }()
	log.Printf("frt-simulator %s listening on %s", version, addr)
	select {
	case err := <-result:
		return err
	case <-ctx.Done():
		deadline, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		return httpd.Shutdown(deadline)
	}
}
