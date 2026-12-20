package web

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/McConfig/telemt-admin/internal/store"
	wa "github.com/McConfig/telemt-admin/internal/webauthn"
	"github.com/go-webauthn/webauthn/protocol"
	lib "github.com/go-webauthn/webauthn/webauthn"
)

// fakeWALimit изображает достигнутый лимит passkeys: сервис WebAuthn
// возвращает store.ErrLimit на старте регистрации.
type fakeWALimit struct{}

func (fakeWALimit) BeginRegistration(lib.User) (*protocol.CredentialCreation, *lib.SessionData, error) {
	return nil, nil, store.ErrLimit
}
func (fakeWALimit) FinishRegistration(lib.User, lib.SessionData, *http.Request) (*lib.Credential, error) {
	return nil, store.ErrLimit
}
func (fakeWALimit) BeginLogin(lib.User) (*protocol.CredentialAssertion, *lib.SessionData, error) {
	return nil, nil, store.ErrLimit
}
func (fakeWALimit) FinishLogin(lib.User, lib.SessionData, *http.Request) (*lib.Credential, error) {
	return nil, store.ErrLimit
}

func TestPasskeyRegisterNameValidation(t *testing.T) {
	s, tok, csrf := coverageServer(t)
	s.passkeys = wa.NewWithProtocol(s.store, fakeWA{})

	rr := httptest.NewRecorder()
	s.Handler().ServeHTTP(rr, apiRequest(t, "POST", "/api/account/webauthn/register/begin",
		`{"password":"long password 123","name":"`+strings.Repeat("я", 65)+`"}`, tok, csrf))
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("длинное имя: код %d, тело %s", rr.Code, rr.Body.String())
	}

	rr = httptest.NewRecorder()
	s.Handler().ServeHTTP(rr, apiRequest(t, "POST", "/api/account/webauthn/register/begin",
		`{"password":"long password 123"}`, tok, csrf))
	if rr.Code != http.StatusOK {
		t.Fatalf("пустое имя: код %d, тело %s", rr.Code, rr.Body.String())
	}
	rr = httptest.NewRecorder()
	s.Handler().ServeHTTP(rr, apiRequest(t, "POST", "/api/account/webauthn/register/finish", `{}`, tok, csrf))
	if rr.Code != http.StatusCreated {
		t.Fatalf("finish после пустого имени: код %d, тело %s", rr.Code, rr.Body.String())
	}
	var created passkeyView
	if err := json.Unmarshal(rr.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	if created.Name != "Passkey" {
		t.Fatalf("имя по умолчанию: %q", created.Name)
	}
}

func TestPasskeyRegisterLimit(t *testing.T) {
	s, tok, csrf := coverageServer(t)
	s.passkeys = wa.NewWithProtocol(s.store, fakeWALimit{})

	rr := httptest.NewRecorder()
	s.Handler().ServeHTTP(rr, apiRequest(t, "POST", "/api/account/webauthn/register/begin",
		`{"password":"long password 123","name":"extra"}`, tok, csrf))
	if rr.Code != http.StatusTooManyRequests {
		t.Fatalf("лимит passkeys: код %d, тело %s", rr.Code, rr.Body.String())
	}
}

func TestPasskeyDeleteLastFactorBlocked(t *testing.T) {
	s, tok, csrf := coverageServer(t)
	ctx := context.Background()
	if err := s.store.CreatePasskey(ctx, store.Passkey{
		ID: "0123456789abcdef", User: "user-admin", Name: "MacBook",
		Credential: lib.Credential{ID: []byte{1, 2, 3}}, CreatedAt: time.Now(),
	}); err != nil {
		t.Fatal(err)
	}
	// Включаем обязательный 2FA без льготного периода: единственный
	// passkey и отсутствие TOTP запрещают удаление последнего фактора.
	if _, _, err := s.settings.Save(ctx, 0, map[string]json.RawMessage{
		"security.require_2fa":            json.RawMessage("true"),
		"security.require_2fa_grace_days": json.RawMessage("0"),
	}, nil); err != nil {
		t.Fatal(err)
	}
	if err := s.store.SetRequire2FASince(ctx, time.Now().Add(-48*time.Hour)); err != nil {
		t.Fatal(err)
	}

	rr := httptest.NewRecorder()
	s.Handler().ServeHTTP(rr, apiRequest(t, "DELETE", "/api/account/webauthn/0123456789abcdef",
		`{"password":"long password 123"}`, tok, csrf))
	if rr.Code != http.StatusConflict {
		t.Fatalf("последний фактор: код %d, тело %s", rr.Code, rr.Body.String())
	}
}

func TestPasskeyLoginFinishThrottled(t *testing.T) {
	s, _, _ := coverageServer(t)
	s.passkeys = wa.NewWithProtocol(s.store, fakeWA{})
	ctx := context.Background()
	pending, err := s.store.CreatePendingTOTP(ctx, "user-admin", "192.0.2.10", "test", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 10; i++ {
		if err := s.store.RecordLoginFailure(ctx, "192.0.2.10", "user-admin"); err != nil {
			t.Fatal(err)
		}
	}

	req := apiRequest(t, "POST", "/api/login/webauthn/finish", `{}`, "", "")
	req.AddCookie(&http.Cookie{Name: cookieName, Value: pending})
	rr := httptest.NewRecorder()
	s.Handler().ServeHTTP(rr, req)
	if rr.Code != http.StatusTooManyRequests {
		t.Fatalf("блокировка по попыткам: код %d, тело %s", rr.Code, rr.Body.String())
	}
}

func TestPasskeyLoginFinishDisabledUser(t *testing.T) {
	s, _, _ := coverageServer(t)
	s.passkeys = wa.NewWithProtocol(s.store, fakeWA{})
	ctx := context.Background()
	if err := s.store.SetDisabled(ctx, "user-admin", true); err != nil {
		t.Fatal(err)
	}
	pending, err := s.store.CreatePendingTOTP(ctx, "user-admin", "192.0.2.11", "test", time.Minute)
	if err != nil {
		t.Fatal(err)
	}

	req := apiRequest(t, "POST", "/api/login/webauthn/finish", `{}`, "", "")
	req.AddCookie(&http.Cookie{Name: cookieName, Value: pending})
	rr := httptest.NewRecorder()
	s.Handler().ServeHTTP(rr, req)
	if rr.Code != http.StatusUnauthorized || !strings.Contains(rr.Body.String(), `"code":"unauthorized"`) {
		t.Fatalf("отключённая учётная запись: код %d, тело %s", rr.Code, rr.Body.String())
	}
}

func TestPasskeyValidationErrors(t *testing.T) {
	s, tok, csrf := coverageServer(t)
	s.passkeys = wa.NewWithProtocol(s.store, fakeWA{})

	rr := httptest.NewRecorder()
	s.Handler().ServeHTTP(rr, apiRequest(t, "POST", "/api/account/webauthn/register/begin",
		`{`, tok, csrf))
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("регистрация: неверный JSON: код %d, тело %s", rr.Code, rr.Body.String())
	}
	rr = httptest.NewRecorder()
	s.Handler().ServeHTTP(rr, apiRequest(t, "DELETE", "/api/account/webauthn/0123456789abcdef",
		`{`, tok, csrf))
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("удаление: неверный JSON: код %d, тело %s", rr.Code, rr.Body.String())
	}

	for _, path := range []string{"/api/login/webauthn/begin", "/api/login/webauthn/finish"} {
		req := apiRequest(t, "POST", path, `{}`, "", "")
		req.AddCookie(&http.Cookie{Name: cookieName, Value: "unknown-pending"})
		rr = httptest.NewRecorder()
		s.Handler().ServeHTTP(rr, req)
		if rr.Code != http.StatusUnauthorized {
			t.Fatalf("%s: неизвестная сессия входа: код %d, тело %s", path, rr.Code, rr.Body.String())
		}
	}
}

func TestPasskeyGenericErrors(t *testing.T) {
	s, tok, csrf := coverageServer(t)
	ctx := context.Background()
	s.passkeys = wa.NewWithProtocol(s.store, fakeWAErr{})
	rr := httptest.NewRecorder()
	s.Handler().ServeHTTP(rr, apiRequest(t, "POST", "/api/account/webauthn/register/begin",
		`{"password":"long password 123","name":"x"}`, tok, csrf))
	if rr.Code != http.StatusInternalServerError {
		t.Fatalf("ошибка начала регистрации: код %d, тело %s", rr.Code, rr.Body.String())
	}

	if err := s.store.CreatePasskey(ctx, store.Passkey{
		ID: "0123456789abcdef", User: "user-admin", Name: "MacBook",
		Credential: lib.Credential{ID: []byte{1, 2, 3}}, CreatedAt: time.Now(),
	}); err != nil {
		t.Fatal(err)
	}
	pending, err := s.store.CreatePendingTOTP(ctx, "user-admin", "192.0.2.10", "test", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	req := apiRequest(t, "POST", "/api/login/webauthn/begin", `{}`, "", "")
	req.AddCookie(&http.Cookie{Name: cookieName, Value: pending})
	rr = httptest.NewRecorder()
	s.Handler().ServeHTTP(rr, req)
	if rr.Code != http.StatusInternalServerError {
		t.Fatalf("ошибка начала входа: код %d, тело %s", rr.Code, rr.Body.String())
	}
}
