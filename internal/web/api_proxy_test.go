package web

import (
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/McConfig/telemt-admin/internal/restart"
	"github.com/McConfig/telemt-admin/internal/store"
	"github.com/McConfig/telemt-admin/internal/telemt"
)

func restartSocket(t *testing.T, handler http.Handler) string {
	t.Helper()
	// Путь unix-сокета ограничен ~104 байтами, поэтому каталог в /tmp.
	dir, err := os.MkdirTemp("/tmp", "telemt-web-restart-")
	if err != nil {
		t.Fatalf("temp dir: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	path := filepath.Join(dir, "restart.sock")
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
	return "unix://" + path
}

func TestProxyConfigRequiresSession(t *testing.T) {
	s, _, _ := coverageServer(t)
	rr := call(t, s, "GET", "/api/proxy/config", "", "", "")
	if rr.Code != http.StatusUnauthorized && rr.Code != http.StatusForbidden {
		t.Fatalf("%d", rr.Code)
	}
}

func TestProxySchemaAndConfig(t *testing.T) {
	s, tok, csrf := coverageServer(t)
	rr := call(t, s, "GET", "/api/proxy/schema", "", tok, "")
	if rr.Code != http.StatusOK {
		t.Fatalf("schema: %d %s", rr.Code, rr.Body.String())
	}
	rr = call(t, s, "GET", "/api/proxy/config", "", tok, "")
	if rr.Code != http.StatusOK {
		t.Fatalf("config: %d %s", rr.Code, rr.Body.String())
	}
	_ = csrf
}

func TestProxyValidateAndApply(t *testing.T) {
	s, tok, csrf := coverageServer(t)
	rr := call(t, s, "POST", "/api/proxy/validate",
		`{"patch":{"censorship":{"tls_domain":"new.example"}}}`, tok, csrf)
	if rr.Code != http.StatusOK {
		t.Fatalf("validate: %d %s", rr.Code, rr.Body.String())
	}
	rr = call(t, s, "POST", "/api/proxy/apply",
		`{"patch":{"censorship":{"tls_domain":"new.example"}},"confirm":true}`, tok, csrf)
	if rr.Code != http.StatusOK {
		t.Fatalf("apply: %d %s", rr.Code, rr.Body.String())
	}
	rr = call(t, s, "GET", "/api/proxy/reload/7", "", tok, "")
	if rr.Code != http.StatusOK {
		t.Fatalf("reload: %d %s", rr.Code, rr.Body.String())
	}
}

func TestProxyApplyReportsRestartRequired(t *testing.T) {
	s, tok, csrf := coverageServer(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/v1/config/validate":
			_, _ = w.Write([]byte(`{"ok":true,"data":{}}`))
		case r.Method == http.MethodGet && r.URL.Path == "/v1/config":
			_, _ = w.Write([]byte(`{"ok":true,"revision":"rev1","data":{}}`))
		case r.Method == http.MethodPatch:
			_, _ = w.Write([]byte(`{"ok":true,"revision":"rev2","data":{"changed_paths":["censorship.tls_domain"],"restart_required":true,"process_restart_required":true,"deferred_process_fields":["censorship.tls_domain"]}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	s.telemt = telemt.New(srv.URL, "", time.Second)
	rr := call(t, s, "POST", "/api/proxy/apply",
		`{"patch":{"censorship":{"tls_domain":"new"}},"confirm":true}`, tok, csrf)
	if rr.Code != http.StatusOK {
		t.Fatalf("%d %s", rr.Code, rr.Body.String())
	}
	body := rr.Body.String()
	if !strings.Contains(body, `"restartRequired":true`) ||
		!strings.Contains(body, `"processRestartRequired":true`) ||
		!strings.Contains(body, `"deferredProcessFields":["censorship.tls_domain"]`) {
		t.Fatalf("ответ без статуса перезапуска: %s", body)
	}
}

func TestProxyApplyRequiresConfirmForDangerousPath(t *testing.T) {
	s, tok, csrf := coverageServer(t)
	rr := call(t, s, "POST", "/api/proxy/apply",
		`{"patch":{"censorship":{"tls_domain":"new.example"}}}`, tok, csrf)
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("%d %s", rr.Code, rr.Body.String())
	}
}

func TestProxyServiceTokenForbidden(t *testing.T) {
	s, _, _ := coverageServer(t)
	tok := seedServiceToken(t, s, store.ScopeAdmin)
	rr := httptest.NewRecorder()
	s.Handler().ServeHTTP(rr, bearerRequest("GET", "/api/proxy/config", tok, ""))
	if rr.Code != http.StatusForbidden {
		t.Fatalf("сервисный токен: %d %s", rr.Code, rr.Body.String())
	}
}

func TestProxyValidateRejectsAccess(t *testing.T) {
	s, tok, csrf := coverageServer(t)
	rr := call(t, s, "POST", "/api/proxy/validate",
		`{"patch":{"access":{"users":{}}}}`, tok, csrf)
	if rr.Code != http.StatusBadRequest || !strings.Contains(rr.Body.String(), "proxy_invalid") {
		t.Fatalf("%d %s", rr.Code, rr.Body.String())
	}
}

func TestProxyUnavailable(t *testing.T) {
	s, tok, _ := coverageServer(t)
	s.telemt = telemt.New("http://127.0.0.1:1", "", 200*time.Millisecond)
	rr := call(t, s, "GET", "/api/proxy/config", "", tok, "")
	if rr.Code != http.StatusServiceUnavailable {
		t.Fatalf("%d %s", rr.Code, rr.Body.String())
	}
}

func TestProxyConflictMapped(t *testing.T) {
	s, tok, csrf := coverageServer(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/v1/config/validate":
			_, _ = w.Write([]byte(`{"ok":true,"data":{}}`))
		case r.Method == http.MethodGet && r.URL.Path == "/v1/config":
			_, _ = w.Write([]byte(`{"ok":true,"revision":"rev1","data":{}}`))
		case r.Method == http.MethodPatch:
			w.WriteHeader(http.StatusConflict)
			_, _ = w.Write([]byte(`{"ok":false,"error":{"code":"revision_conflict","message":"stale"}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	s.telemt = telemt.New(srv.URL, "", time.Second)
	rr := call(t, s, "POST", "/api/proxy/apply",
		`{"patch":{"censorship":{"tls_domain":"new"}},"confirm":true}`, tok, csrf)
	if rr.Code != http.StatusConflict || !strings.Contains(rr.Body.String(), "proxy_conflict") {
		t.Fatalf("%d %s", rr.Code, rr.Body.String())
	}
}

func TestProxySchemaCached(t *testing.T) {
	s, tok, _ := coverageServer(t)
	for i := 0; i < 2; i++ {
		rr := call(t, s, "GET", "/api/proxy/schema", "", tok, "")
		if rr.Code != http.StatusOK {
			t.Fatalf("схема %d: %d %s", i, rr.Code, rr.Body.String())
		}
	}
}

func TestProxyValidateUnavailable(t *testing.T) {
	s, tok, csrf := coverageServer(t)
	s.telemt = telemt.New("http://127.0.0.1:1", "", 200*time.Millisecond)
	rr := call(t, s, "POST", "/api/proxy/validate", `{"patch":{"censorship":{"mask":true}}}`, tok, csrf)
	if rr.Code != http.StatusServiceUnavailable {
		t.Fatalf("%d %s", rr.Code, rr.Body.String())
	}
}

func TestProxyReloadBadID(t *testing.T) {
	s, tok, _ := coverageServer(t)
	rr := call(t, s, "GET", "/api/proxy/reload/abc", "", tok, "")
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("%d %s", rr.Code, rr.Body.String())
	}
}

func TestProxyApplyEmptyPatch(t *testing.T) {
	s, tok, csrf := coverageServer(t)
	rr := call(t, s, "POST", "/api/proxy/apply", `{"patch":{},"confirm":true}`, tok, csrf)
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("%d %s", rr.Code, rr.Body.String())
	}
}

func TestProxyUnavailableReads(t *testing.T) {
	s, tok, _ := coverageServer(t)
	s.telemt = nil
	for _, path := range []string{"/api/proxy/schema", "/api/proxy/config"} {
		rr := call(t, s, "GET", path, "", tok, "")
		if rr.Code != http.StatusServiceUnavailable {
			t.Fatalf("%s: %d %s", path, rr.Code, rr.Body.String())
		}
	}
}

func TestProxyApplyInvalidPatch(t *testing.T) {
	s, tok, csrf := coverageServer(t)
	rr := call(t, s, "POST", "/api/proxy/apply",
		`{"patch":{"access":{"users":{}}},"confirm":true}`, tok, csrf)
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("%d %s", rr.Code, rr.Body.String())
	}
}

func TestProxyValidateEmptyPatch(t *testing.T) {
	s, tok, csrf := coverageServer(t)
	rr := call(t, s, "POST", "/api/proxy/validate", `{"patch":{}}`, tok, csrf)
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("%d %s", rr.Code, rr.Body.String())
	}
}

func TestProxyRestartUnavailable(t *testing.T) {
	s, tok, csrf := coverageServer(t)
	s.restart = restart.NewClient("", "", time.Second)
	rr := call(t, s, "POST", "/api/proxy/restart", "", tok, csrf)
	if rr.Code != http.StatusServiceUnavailable {
		t.Fatalf("%d %s", rr.Code, rr.Body.String())
	}
}

func TestProxyRestartSucceeds(t *testing.T) {
	s, tok, csrf := coverageServer(t)
	var hits int
	addr := restartSocket(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/restart" {
			hits++
			w.WriteHeader(http.StatusNoContent)
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	s.restart = restart.NewClient(addr, "0123456789abcdef", time.Second)
	rr := call(t, s, "POST", "/api/proxy/restart", "", tok, csrf)
	if rr.Code != http.StatusOK {
		t.Fatalf("%d %s", rr.Code, rr.Body.String())
	}
	if hits != 1 {
		t.Fatalf("сервис перезапуска вызван %d раз", hits)
	}
	if !strings.Contains(rr.Body.String(), `"ready":true`) {
		t.Fatalf("нет признака готовности: %s", rr.Body.String())
	}
}

func TestProxyRestartServiceFailure(t *testing.T) {
	s, tok, csrf := coverageServer(t)
	addr := restartSocket(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "boom", http.StatusInternalServerError)
	}))
	s.restart = restart.NewClient(addr, "0123456789abcdef", time.Second)
	rr := call(t, s, "POST", "/api/proxy/restart", "", tok, csrf)
	if rr.Code != http.StatusBadGateway {
		t.Fatalf("%d %s", rr.Code, rr.Body.String())
	}
}

func TestProxyRestartForbiddenRoles(t *testing.T) {
	s, _, _ := coverageServer(t)
	var hits int
	addr := restartSocket(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits++
		w.WriteHeader(http.StatusNoContent)
	}))
	s.restart = restart.NewClient(addr, "0123456789abcdef", time.Second)

	viewer, viewerCSRF := seedSession(t, s, store.RoleViewer)
	rr := call(t, s, "POST", "/api/proxy/restart", "", viewer, viewerCSRF)
	if rr.Code != http.StatusForbidden {
		t.Fatalf("viewer: %d %s", rr.Code, rr.Body.String())
	}

	svcTok := seedServiceToken(t, s, store.ScopeAdmin)
	rr = httptest.NewRecorder()
	s.Handler().ServeHTTP(rr, bearerRequest("POST", "/api/proxy/restart", svcTok, ""))
	if rr.Code != http.StatusForbidden {
		t.Fatalf("сервисный токен: %d %s", rr.Code, rr.Body.String())
	}
	if hits != 0 {
		t.Fatalf("сервис перезапуска вызван %d раз", hits)
	}
}
