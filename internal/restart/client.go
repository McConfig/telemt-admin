package restart

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"
)

// Client вызывает сервис перезапуска telemt.
type Client struct {
	baseURL string
	socket  string
	token   string
	http    *http.Client
}

// NewClient собирает клиент. Пустой baseURL выключает перезапуск.
// Поддерживаются только https-адрес и unix-сокет: Bearer-токен нельзя
// передавать по открытому HTTP.
func NewClient(baseURL, token string, timeout time.Duration) *Client {
	raw := strings.TrimSpace(baseURL)
	c := &Client{
		baseURL: strings.TrimRight(raw, "/"),
		token:   token,
		http: &http.Client{
			Timeout: timeout,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
	}
	if strings.HasPrefix(raw, "unix://") {
		c.socket = strings.TrimPrefix(raw, "unix://")
		c.baseURL = "http://unix"
		transport := &http.Transport{
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				var dialer net.Dialer
				return dialer.DialContext(ctx, "unix", c.socket)
			},
		}
		c.http.Transport = transport
	}
	return c
}

// Enabled сообщает, настроен ли сервис перезапуска.
func (c *Client) Enabled() bool {
	return c != nil && c.baseURL != "" && c.token != ""
}

// Restart просит сервис перезапустить контейнер telemt.
func (c *Client) Restart(ctx context.Context) error {
	if !c.Enabled() {
		return fmt.Errorf("сервис перезапуска не настроен")
	}
	if c.socket == "" && !strings.HasPrefix(c.baseURL, "https://") {
		return fmt.Errorf("сервис перезапуска: нужен https- или unix-адрес")
	}
	if c.socket != "" && !strings.HasPrefix(c.socket, "/") {
		return fmt.Errorf("сервис перезапуска: путь к unix-сокету должен быть абсолютным")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/restart", nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("запрос перезапуска: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<10))
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusNoContent {
		msg := strings.TrimSpace(string(body))
		if msg == "" {
			msg = resp.Status
		}
		return fmt.Errorf("сервис перезапуска: %s", msg)
	}
	return nil
}
