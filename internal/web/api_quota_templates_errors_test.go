package web

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/McConfig/telemt-admin/internal/store"
)

// Тесты ошибок расписания сброса квоты и шаблонов лимитов: проверяют
// авторизацию, валидацию имени и разбор JSON до обращения к хранилищу.
func TestQuotaResetAPIErrors(t *testing.T) {
	s, tok, csrf := coverageServer(t)
	viewer, viewerCSRF := seedSession(t, s, store.RoleViewer)

	cases := []struct {
		name   string
		method string
		path   string
		body   string
		token  string
		csrf   string
		want   int
	}{
		{"GET: нет прав", "GET", "/api/users/main/quota-reset", "", viewer, "", http.StatusForbidden},
		{"GET: недопустимое имя", "GET", "/api/users/bad!name/quota-reset", "", tok, "", http.StatusBadRequest},
		{"PUT: нет прав", "PUT", "/api/users/main/quota-reset", `{"mode":"off"}`, viewer, viewerCSRF, http.StatusForbidden},
		{"PUT: недопустимое имя", "PUT", "/api/users/bad!name/quota-reset", `{"mode":"off"}`, tok, csrf, http.StatusBadRequest},
		{"PUT: неверный JSON", "PUT", "/api/users/main/quota-reset", `{`, tok, csrf, http.StatusBadRequest},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rr := httptest.NewRecorder()
			s.Handler().ServeHTTP(rr, apiRequest(t, tc.method, tc.path, tc.body, tc.token, tc.csrf))
			if rr.Code != tc.want {
				t.Fatalf("%s: код %d, тело %s", tc.name, rr.Code, rr.Body.String())
			}
		})
	}
}

func TestSettingsTemplatesAPIErrors(t *testing.T) {
	s, tok, csrf := coverageServer(t)
	viewer, viewerCSRF := seedSession(t, s, store.RoleViewer)

	cases := []struct {
		name   string
		method string
		path   string
		body   string
		token  string
		csrf   string
		want   int
	}{
		{"список: нет прав", "GET", "/api/settings/templates", "", viewer, "", http.StatusForbidden},
		{"сохранение: нет прав", "POST", "/api/settings/templates", `{"name":"router"}`, viewer, viewerCSRF, http.StatusForbidden},
		{"удаление: нет прав", "DELETE", "/api/settings/templates/router", "", viewer, viewerCSRF, http.StatusForbidden},
		{"по умолчанию: нет прав", "PUT", "/api/settings/templates/default", `{"name":"router"}`, viewer, viewerCSRF, http.StatusForbidden},
		{"сохранение: неверный JSON", "POST", "/api/settings/templates", `{`, tok, csrf, http.StatusBadRequest},
		{"по умолчанию: неверный JSON", "PUT", "/api/settings/templates/default", `{`, tok, csrf, http.StatusBadRequest},
		{"по умолчанию: пустое имя", "PUT", "/api/settings/templates/default", `{"name":"  "}`, tok, csrf, http.StatusBadRequest},
		{"по умолчанию: неизвестный шаблон", "PUT", "/api/settings/templates/default", `{"name":"missing"}`, tok, csrf, http.StatusNotFound},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rr := httptest.NewRecorder()
			s.Handler().ServeHTTP(rr, apiRequest(t, tc.method, tc.path, tc.body, tc.token, tc.csrf))
			if rr.Code != tc.want {
				t.Fatalf("%s: код %d, тело %s", tc.name, rr.Code, rr.Body.String())
			}
		})
	}
}

func TestAdminAPIGuards(t *testing.T) {
	s, tok, csrf := coverageServer(t)
	viewer, viewerCSRF := seedSession(t, s, store.RoleViewer)

	cases := []struct {
		name   string
		method string
		path   string
		token  string
		csrf   string
		want   int
	}{
		{"бэкапы: нет прав", "GET", "/api/settings/backups", viewer, "", http.StatusForbidden},
		{"система: нет прав", "GET", "/api/settings/system", viewer, "", http.StatusForbidden},
		{"история: нет прав", "GET", "/api/settings/history", viewer, "", http.StatusForbidden},
		{"вебхук: нет прав", "POST", "/api/settings/webhook/test", viewer, viewerCSRF, http.StatusForbidden},
		{"снимок: нет прав", "POST", "/api/settings/backups/snapshot", viewer, viewerCSRF, http.StatusForbidden},
		{"админы: список без прав", "GET", "/api/admins", viewer, "", http.StatusForbidden},
		{"админы: создание без прав", "POST", "/api/admins", viewer, viewerCSRF, http.StatusForbidden},
		{"админы: изменение без прав", "PATCH", "/api/admins/user-admin", viewer, viewerCSRF, http.StatusForbidden},
		{"админы: удаление без прав", "DELETE", "/api/admins/user-admin", viewer, viewerCSRF, http.StatusForbidden},
		{"админы: сброс пароля без прав", "POST", "/api/admins/user-admin/password", viewer, viewerCSRF, http.StatusForbidden},
		{"админы: отзыв сессий без прав", "POST", "/api/admins/user-admin/sessions/revoke", viewer, viewerCSRF, http.StatusForbidden},
		{"админы: сброс TOTP без прав", "POST", "/api/admins/user-admin/totp-reset", viewer, viewerCSRF, http.StatusForbidden},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rr := httptest.NewRecorder()
			s.Handler().ServeHTTP(rr, apiRequest(t, tc.method, tc.path, "{}", tc.token, tc.csrf))
			if rr.Code != tc.want {
				t.Fatalf("%s: код %d, тело %s", tc.name, rr.Code, rr.Body.String())
			}
		})
	}

	rr := httptest.NewRecorder()
	s.Handler().ServeHTTP(rr, apiRequest(t, "POST", "/api/settings/webhook/test", "", tok, csrf))
	if rr.Code != http.StatusServiceUnavailable {
		t.Fatalf("вебхук без уведомлений: код %d, тело %s", rr.Code, rr.Body.String())
	}
}
