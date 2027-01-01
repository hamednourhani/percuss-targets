package main

import (
	"log"
	"net/http"
	"os"
	"time"

	"github.com/hamednourhani/percuss-targets/parcel-shipping/internal/service"
)

func main() {
	dataDir := os.Getenv("DATA_DIR")
	if dataDir == "" {
		dataDir = "/tmp/parcel-data"
	}
	apiAddr := os.Getenv("API_ADDR")
	if apiAddr == "" {
		apiAddr = ":8080"
	}
	adminAddr := os.Getenv("ADMIN_ADDR")
	if adminAddr == "" {
		adminAddr = ":8081"
	}
	faults := service.ParseFaults(os.Getenv("FAULTS"))

	store, err := service.NewStore(dataDir)
	if err != nil {
		log.Fatalf("init store: %v", err)
	}
	defer func() { _ = store.Close() }()

	svc := service.NewService(store, faults)

	adminSrv := &http.Server{
		Addr:              adminAddr,
		Handler:           svc.AdminHandler(),
		ReadHeaderTimeout: 5 * time.Second,
	}
	go func() {
		log.Printf("admin server listening on %s", adminAddr)
		if err := adminSrv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("admin server: %v", err)
		}
	}()

	apiSrv := &http.Server{
		Addr:              apiAddr,
		Handler:           svc.APIHandler(),
		ReadHeaderTimeout: 10 * time.Second,
	}
	log.Printf("api server listening on %s", apiAddr)
	if err := apiSrv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		log.Fatalf("api server: %v", err)
	}
}
