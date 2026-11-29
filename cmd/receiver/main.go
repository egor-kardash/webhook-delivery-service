package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/egor-kardash/webhook-delivery-service/internal/receiver"
)

func main() {
	if err := run(); err != nil {
		slog.Error("receiver stopped", "error", err)
		os.Exit(1)
	}
}

func run() error {
	var (
		addr      string
		secret    string
		tolerance time.Duration
	)

	flag.StringVar(&addr, "addr", ":9090", "HTTP listen address")
	flag.StringVar(&secret, "secret", "", "webhook signing secret")
	flag.DurationVar(&tolerance, "tolerance", 5*time.Minute, "allowed timestamp skew")
	flag.Parse()

	h, err := receiver.New(secret, tolerance)
	if err != nil {
		return fmt.Errorf("init receiver: %w", err)
	}

	mux := http.NewServeMux()
	mux.Handle("POST /hook", h)
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})

	srv := &http.Server{
		Addr:              addr,
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       5 * time.Second,
		WriteTimeout:      10 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("listen on %s: %w", addr, err)
	}

	slog.Info("http server listening", "addr", ln.Addr().String())

	serveErr := make(chan error, 1)
	go func() {
		serveErr <- srv.Serve(ln)
	}()

	select {
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()

		if err := srv.Shutdown(shutdownCtx); err != nil {
			_ = srv.Close()
			return fmt.Errorf("shutdown http server: %w", err)
		}

		slog.Info("receiver stopped")
		return nil

	case err := <-serveErr:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return fmt.Errorf("serve http: %w", err)
	}
}
