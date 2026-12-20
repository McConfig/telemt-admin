package web

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// Тесты ошибок API сервисов: валидация запросов и ответы на отсутствующие
// объекты. Покрывают ветки, которые не доходят до хранилища.
func TestServiceCreateValidation(t *testing.T) {
	s, tok, csrf := coverageServer(t)
	cases := []struct {
		name string
		body string
		want int
	}{
		{"имя с заглавными", `{"name":"Bad","scope":"read"}`, http.StatusBadRequest},
		{"имя со спецсимволом", `{"name":"bad name","scope":"read"}`, http.StatusBadRequest},
		{"пустое имя", `{"name":"","scope":"read"}`, http.StatusBadRequest},
		{"длинное описание", `{"name":"ok1","description":"` + strings.Repeat("я", 201) + `","scope":"read"}`, http.StatusBadRequest},
		{"неизвестные права", `{"name":"ok2","scope":"root"}`, http.StatusBadRequest},
		{"неверный JSON", `{"name":`, http.StatusBadRequest},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rr := httptest.NewRecorder()
			s.Handler().ServeHTTP(rr, apiRequest(t, "POST", "/api/services", tc.body, tok, csrf))
			if rr.Code != tc.want {
				t.Fatalf("%s: код %d, тело %s", tc.name, rr.Code, rr.Body.String())
			}
		})
	}

	mustServiceAPI(t, s, tok, csrf, "dup", "read")
	rr := httptest.NewRecorder()
	s.Handler().ServeHTTP(rr, apiRequest(t, "POST", "/api/services",
		`{"name":"dup","scope":"read"}`, tok, csrf))
	if rr.Code != http.StatusConflict {
		t.Fatalf("дубликат: код %d, тело %s", rr.Code, rr.Body.String())
	}
}

func TestServiceUpdateValidation(t *testing.T) {
	s, tok, csrf := coverageServer(t)
	mustServiceAPI(t, s, tok, csrf, "svc", "read")

	cases := []struct {
		name string
		path string
		body string
		want int
	}{
		{"недопустимое имя", "/api/services/BAD", `{"scope":"read"}`, http.StatusBadRequest},
		{"нет изменений", "/api/services/svc", `{}`, http.StatusBadRequest},
		{"неверный JSON", "/api/services/svc", `{`, http.StatusBadRequest},
		{"неизвестный сервис", "/api/services/missing", `{"scope":"read"}`, http.StatusNotFound},
		{"длинное описание", "/api/services/svc", `{"description":"` + strings.Repeat("я", 201) + `"}`, http.StatusBadRequest},
		{"неизвестные права", "/api/services/svc", `{"scope":"root"}`, http.StatusBadRequest},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rr := httptest.NewRecorder()
			s.Handler().ServeHTTP(rr, apiRequest(t, "PATCH", tc.path, tc.body, tok, csrf))
			if rr.Code != tc.want {
				t.Fatalf("%s: код %d, тело %s", tc.name, rr.Code, rr.Body.String())
			}
		})
	}
}

func TestServiceDeleteValidation(t *testing.T) {
	s, tok, csrf := coverageServer(t)
	mustServiceAPI(t, s, tok, csrf, "gone", "read")

	cases := []struct {
		name string
		path string
		body string
		want int
	}{
		{"недопустимое имя", "/api/services/BAD", `{"confirm":"BAD"}`, http.StatusBadRequest},
		{"неверный JSON", "/api/services/gone", `{`, http.StatusBadRequest},
		{"неизвестный сервис", "/api/services/missing", `{"confirm":"missing"}`, http.StatusNotFound},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rr := httptest.NewRecorder()
			s.Handler().ServeHTTP(rr, apiRequest(t, "DELETE", tc.path, tc.body, tok, csrf))
			if rr.Code != tc.want {
				t.Fatalf("%s: код %d, тело %s", tc.name, rr.Code, rr.Body.String())
			}
		})
	}
}

func TestServiceTokenValidation(t *testing.T) {
	s, tok, csrf := coverageServer(t)
	mustServiceAPI(t, s, tok, csrf, "tokens", "read")

	cases := []struct {
		name   string
		method string
		path   string
		body   string
		want   int
	}{
		{"список: недопустимое имя", "GET", "/api/services/BAD/tokens", "", http.StatusBadRequest},
		{"список: неизвестный сервис", "GET", "/api/services/missing/tokens", "", http.StatusNotFound},
		{"выпуск: неверный JSON", "POST", "/api/services/tokens/tokens", `{`, http.StatusBadRequest},
		{"выпуск: длинная метка", "POST", "/api/services/tokens/tokens", `{"label":"` + strings.Repeat("x", 65) + `"}`, http.StatusBadRequest},
		{"выпуск: отрицательный срок", "POST", "/api/services/tokens/tokens", `{"expiresInDays":-1}`, http.StatusBadRequest},
		{"выпуск: слишком большой срок", "POST", "/api/services/tokens/tokens", `{"expiresInDays":3651}`, http.StatusBadRequest},
		{"выпуск: неизвестный сервис", "POST", "/api/services/missing/tokens", `{}`, http.StatusNotFound},
		{"отзыв: недопустимое имя", "DELETE", "/api/services/BAD/tokens/0123456789abcdef", "", http.StatusBadRequest},
		{"отзыв: неверный id", "DELETE", "/api/services/tokens/tokens/zzz", "", http.StatusNotFound},
		{"отзыв: неизвестный токен", "DELETE", "/api/services/tokens/tokens/0123456789abcdef", "", http.StatusNotFound},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rr := httptest.NewRecorder()
			s.Handler().ServeHTTP(rr, apiRequest(t, tc.method, tc.path, tc.body, tok, csrf))
			if rr.Code != tc.want {
				t.Fatalf("%s: код %d, тело %s", tc.name, rr.Code, rr.Body.String())
			}
		})
	}
}
