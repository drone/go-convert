package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"github.com/drone/go-convert/internal/mesh"
	"github.com/drone/go-convert/service"
)

func main() {
	grpcPort     := intEnv("PORT", 8090)
	httpPort     := intEnv("HTTP_PORT", 8092)
	maxBatchSize := intEnv("MAX_BATCH_SIZE", 100)
	maxYAMLBytes := int64(intEnv("MAX_YAML_BYTES", 5*1024*1024)) // 5 MB default

	logLevel := slog.LevelInfo
	if os.Getenv("LOG_LEVEL") == "debug" {
		logLevel = slog.LevelDebug
	}
	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: logLevel}))
	slog.SetDefault(logger)

	// SPIRE mesh identity (inbound only; go-convert makes no outbound Harness calls).
	// Fully opt-in: with MESH_IDENTITY_INBOUND_ENABLED/OUTBOUND_ENABLED both false (the
	// default), this returns a noop holder and the gRPC server behaves exactly as before.
	meshHolder, err := mesh.BootstrapFromEnv(context.Background(), mesh.ServiceGoConvert)
	if err != nil {
		logger.Error("failed to bootstrap mesh identity", "err", err)
		os.Exit(1)
	}
	logger.Info("mesh identity bootstrapped",
		"inbound", meshHolder.InboundEnabled(),
		"outbound", meshHolder.OutboundEnabled(),
		"audience", mesh.ServiceGoConvert,
	)

	srv := service.NewServer(httpPort, grpcPort, maxBatchSize, maxYAMLBytes, logger, meshHolder)

	// Start gRPC server in a separate goroutine.
	go func() {
		if err := srv.StartGRPC(); err != nil {
			logger.Error("gRPC server exited with error", "err", err)
			os.Exit(1)
		}
	}()

	// Graceful shutdown on SIGINT / SIGTERM.
	go func() {
		sigCh := make(chan os.Signal, 1)
		signal.Notify(sigCh, syscall.SIGTERM, syscall.SIGINT)
		<-sigCh
		logger.Info("shutdown signal received")
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := srv.Stop(ctx); err != nil {
			logger.Error("graceful shutdown error", "err", err)
		}
	}()

	if err := srv.Start(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		logger.Error("server exited with error", "err", err)
		os.Exit(1)
	}
	logger.Info("server stopped")
}

func intEnv(key string, defaultVal int) int {
	if v := os.Getenv(key); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			return n
		}
	}
	return defaultVal
}
