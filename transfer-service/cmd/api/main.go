package main

import (
	"context"
	"log"
	"os/signal"
	"syscall"
	"time"

	"github.com/JoelTeoGom/ledger/transfer-service/internal/adapters/in/httpapi"
	"github.com/JoelTeoGom/ledger/transfer-service/internal/adapters/out/postgres"
	"github.com/JoelTeoGom/ledger/transfer-service/internal/config"
	"github.com/JoelTeoGom/ledger/transfer-service/internal/service"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	config, err := config.Load()
	if err != nil {
		log.Fatalf("load config: %v", err)
	}

	pool, err := postgres.Open(ctx, config.DatabaseDSN)
	if err != nil {
		log.Fatalf("open database: %v", err)
	}

	transferRepository := postgres.NewTransferRepository(pool)
	transferService := service.NewTransferService(transferRepository, time.Now)

	server := httpapi.NewServer(httpapi.Options{
		Address:        config.ServerAddress,
		ServiceName:    config.ServiceName,
		ServiceVersion: config.ServiceVersion,
	}, transferService)

	serverErrors := make(chan error, 1)
	go func() {
		serverErrors <- server.Start()
	}()

	select {
	case err := <-serverErrors:
		pool.Close()
		log.Fatalf("http server: %v", err)
	case <-ctx.Done():
	}

	shutdownContext, cancel := context.WithTimeout(context.Background(), config.ShutdownGracePeriod)
	defer cancel()

	if err := server.Shutdown(shutdownContext); err != nil {
		log.Printf("shutdown http server: %v", err)
	}

	pool.Close()
}
