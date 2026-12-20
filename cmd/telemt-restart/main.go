package main

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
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
	listen := getenv("RESTART_LISTEN", "unix:///run/telemt-restart/restart.sock")

	service, err := restart.NewServer(token, container, socket)
	if err != nil {
		slog.Error("сервис перезапуска не запущен", "err", err)
		os.Exit(1)
	}

	if !strings.HasPrefix(listen, "unix://") {
		slog.Error("RESTART_LISTEN: нужен unix:// адрес, открытый HTTP не используется")
		os.Exit(1)
	}
	socketPath := strings.TrimPrefix(listen, "unix://")
	if !filepath.IsAbs(socketPath) {
		slog.Error("RESTART_LISTEN: путь к unix-сокету должен быть абсолютным", "addr", listen)
		os.Exit(1)
	}
	if err := os.MkdirAll(filepath.Dir(socketPath), 0o750); err != nil {
		slog.Error("не удалось создать каталог unix-сокета", "err", err)
		os.Exit(1)
	}
	if info, err := os.Lstat(socketPath); err == nil {
		if info.Mode()&os.ModeSocket == 0 {
			slog.Error("RESTART_LISTEN: путь занят не сокетом", "path", socketPath)
			os.Exit(1)
		}
		if err := os.Remove(socketPath); err != nil {
			slog.Error("не удалось удалить старый unix-сокет", "err", err)
			os.Exit(1)
		}
	} else if !os.IsNotExist(err) {
		slog.Error("не удалось проверить unix-сокет", "err", err)
		os.Exit(1)
	}

	listener, err := net.Listen("unix", socketPath)
	if err != nil {
		slog.Error("не удалось открыть unix-сокет", "err", err)
		os.Exit(1)
	}
	defer func() {
		_ = listener.Close()
		_ = os.Remove(socketPath)
	}()

	server := &http.Server{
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
		if err := server.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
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
