package restart

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func dockerSocket(t *testing.T, handler http.Handler) string {
	t.Helper()
	// Путь unix-сокета ограничен ~104 байтами, а TMPDIR на macOS длинный,
	// поэтому создаём короткий каталог именно в /tmp.
	dir, err := os.MkdirTemp("/tmp", "telemt-restart-")
	if err != nil {
		t.Fatalf("temp dir: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	path := filepath.Join(dir, "docker.sock")
	ln, err := net.Listen("unix", path)
	if err != nil {
		t.Fatalf("unix listen: %v", err)
	}
	server := &http.Server{Handler: handler}
	go func() { _ = server.Serve(ln) }()
	t.Cleanup(func() {
		_ = server.Close()
		_ = os.Remove(path)
	})
	return path
}

func TestServerRestartsTargetContainer(t *testing.T) {
	var gotPath, gotMethod string
	socket := dockerSocket(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath, gotMethod = r.URL.Path, r.Method
		w.WriteHeader(http.StatusNoContent)
	}))
	svc, err := NewServer("0123456789abcdef", "telemt", socket)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "/restart", nil)
	req.Header.Set("Authorization", "Bearer 0123456789abcdef")
	rr := httptest.NewRecorder()
	svc.Handler().ServeHTTP(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("%d %s", rr.Code, rr.Body.String())
	}
	if gotMethod != http.MethodPost || gotPath != "/containers/telemt/restart" {
		t.Fatalf("%s %s", gotMethod, gotPath)
	}
}

func TestServerRejectsBadRequests(t *testing.T) {
	socket := dockerSocket(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	svc, err := NewServer("0123456789abcdef", "telemt", socket)
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name   string
		method string
		token  string
		status int
	}{
		{"без токена", http.MethodPost, "", http.StatusUnauthorized},
		{"чужой токен", http.MethodPost, "Bearer wrong", http.StatusUnauthorized},
		{"не POST", http.MethodGet, "Bearer 0123456789abcdef", http.StatusMethodNotAllowed},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(tc.method, "/restart", nil)
			if tc.token != "" {
				req.Header.Set("Authorization", tc.token)
			}
			rr := httptest.NewRecorder()
			svc.Handler().ServeHTTP(rr, req)
			if rr.Code != tc.status {
				t.Fatalf("%d %s", rr.Code, rr.Body.String())
			}
		})
	}
}

func TestServerReturnsDockerError(t *testing.T) {
	socket := dockerSocket(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"message":"boom"}`))
	}))
	svc, err := NewServer("0123456789abcdef", "telemt", socket)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "/restart", nil)
	req.Header.Set("Authorization", "Bearer 0123456789abcdef")
	rr := httptest.NewRecorder()
	svc.Handler().ServeHTTP(rr, req)
	if rr.Code != http.StatusBadGateway {
		t.Fatalf("%d %s", rr.Code, rr.Body.String())
	}
}

func TestNewServerValidates(t *testing.T) {
	if _, err := NewServer("short", "telemt", "/tmp/docker.sock"); err == nil {
		t.Fatal("короткий токен принят")
	}
	if _, err := NewServer("0123456789abcdef", "bad name", "/tmp/docker.sock"); err == nil {
		t.Fatal("недопустимое имя контейнера принято")
	}
	if _, err := NewServer("0123456789abcdef", "telemt", ""); err == nil {
		t.Fatal("пустой сокет принят")
	}
}

func TestClientRestart(t *testing.T) {
	var auth, path string
	socket := dockerSocket(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth, path = r.Header.Get("Authorization"), r.URL.Path
		w.WriteHeader(http.StatusOK)
	}))
	client := NewClient("unix://"+socket, "0123456789abcdef", time.Second)
	if !client.Enabled() {
		t.Fatal("клиент не включён")
	}
	if err := client.Restart(context.Background()); err != nil {
		t.Fatal(err)
	}
	if auth != "Bearer 0123456789abcdef" || path != "/restart" {
		t.Fatalf("%q %q", auth, path)
	}
}

func TestClientErrors(t *testing.T) {
	if err := NewClient("", "", time.Second).Restart(context.Background()); err == nil {
		t.Fatal("выключенный клиент не вернул ошибку")
	}
	if err := NewClient("http://telemt-restart:8091", "0123456789abcdef", time.Second).Restart(context.Background()); err == nil {
		t.Fatal("клиент отправил токен по открытому HTTP")
	}
	if err := NewClient("unix://relative.sock", "0123456789abcdef", time.Second).Restart(context.Background()); err == nil {
		t.Fatal("клиент принял относительный путь к unix-сокету")
	}
	socket := dockerSocket(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte("нет"))
	}))
	if err := NewClient("unix://"+socket, "0123456789abcdef", time.Second).Restart(context.Background()); err == nil {
		t.Fatal("ошибка сервиса не вернулась")
	}
}

func TestClientDoesNotFollowRedirect(t *testing.T) {
	var otherHits int
	socket := dockerSocket(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/restart" {
			http.Redirect(w, r, "/other", http.StatusFound)
			return
		}
		otherHits++
		w.WriteHeader(http.StatusOK)
	}))
	if err := NewClient("unix://"+socket, "0123456789abcdef", time.Second).Restart(context.Background()); err == nil {
		t.Fatal("перенаправление не отклонено")
	}
	if otherHits != 0 {
		t.Fatalf("клиент перешёл по перенаправлению %d раз", otherHits)
	}
}
