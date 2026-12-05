package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/McConfig/telemt-admin/internal/restart"
)

func getenv(key, def string) string {
	if value := strings.TrimSpace(os.Getenv(key)); value != "" {
		return value
	}
	return def
}

func main() {
	token := strings.TrimSpace(os.Getenv("RESTART_TOKEN"))
	container := getenv("RESTART_TARGET", "telemt")
	socket := getenv("RESTART_DOCKER_SOCKET", "/var/run/docker.sock")
	listen := getenv("RESTART_LISTEN", ":8091")

	service, err := restart.NewServer(token, container, socket)
	if err != nil {
		slog.Error("сервис перезапуска не запущен", "err", err)
		os.Exit(1)
	}

	server := &http.Server{
		Addr:              listen,
		Handler:           service.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	go func() {
		slog.Info("сервис перезапуска слушает", "addr", listen, "container", container)
		if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			slog.Error("HTTP-сервер остановился", "err", err)
			stop()
		}
	}()

	<-ctx.Done()
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := server.Shutdown(shutdownCtx); err != nil {
		slog.Warn("остановка сервера", "err", err)
	}
}
