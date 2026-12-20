package restart

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"time"
)

var containerPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]*$`)

// Server — узкий HTTP-сервис: перезапускает ровно один контейнер.
type Server struct {
	token     string
	container string
	http      *http.Client
}

// NewServer проверяет параметры и собирает сервис.
func NewServer(token, container, socketPath string) (*Server, error) {
	if len(token) < 16 {
		return nil, fmt.Errorf("RESTART_TOKEN: нужен секрет не короче 16 символов")
	}
	if !containerPattern.MatchString(container) {
		return nil, fmt.Errorf("RESTART_TARGET %q: недопустимое имя контейнера", container)
	}
	if socketPath == "" {
		return nil, fmt.Errorf("RESTART_DOCKER_SOCKET: пустой путь к сокету")
	}
	transport := &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var dialer net.Dialer
			return dialer.DialContext(ctx, "unix", socketPath)
		},
	}
	return &Server{
		token:     token,
		container: container,
		http:      &http.Client{Transport: transport, Timeout: 20 * time.Second},
	}, nil
}

// Handler возвращает маршруты сервиса.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = w.Write([]byte("ok\n"))
	})
	mux.HandleFunc("/restart", s.handleRestart)
	return mux
}

func (s *Server) handleRestart(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		writeError(w, http.StatusMethodNotAllowed, "нужен POST")
		return
	}
	if !s.authorized(r) {
		writeError(w, http.StatusUnauthorized, "неверный токен")
		return
	}
	if err := s.restart(r.Context()); err != nil {
		slog.Warn("перезапуск контейнера не удался", "container", s.container, "err", err)
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	slog.Info("контейнер перезапущен", "container", s.container)
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_ = json.NewEncoder(w).Encode(map[string]any{"restarted": true, "container": s.container})
}

func (s *Server) authorized(r *http.Request) bool {
	const prefix = "Bearer "
	header := r.Header.Get("Authorization")
	if len(header) <= len(prefix) || header[:len(prefix)] != prefix {
		return false
	}
	got := header[len(prefix):]
	return subtle.ConstantTimeCompare([]byte(got), []byte(s.token)) == 1
}

func (s *Server) restart(ctx context.Context) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost,
		"http://docker/containers/"+url.PathEscape(s.container)+"/restart?t=10", nil)
	if err != nil {
		return err
	}
	resp, err := s.http.Do(req)
	if err != nil {
		return fmt.Errorf("docker API: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusNoContent {
		var body struct {
			Message string `json:"message"`
		}
		_ = json.NewDecoder(resp.Body).Decode(&body)
		if body.Message == "" {
			body.Message = resp.Status
		}
		return fmt.Errorf("docker API: %s", body.Message)
	}
	return nil
}

func writeError(w http.ResponseWriter, status int, message string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": message})
}
