package restart

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// Client вызывает сервис перезапуска telemt.
type Client struct {
	baseURL string
	token   string
	http    *http.Client
}

// NewClient собирает клиент. Пустой baseURL выключает перезапуск.
func NewClient(baseURL, token string, timeout time.Duration) *Client {
	return &Client{
		baseURL: strings.TrimRight(strings.TrimSpace(baseURL), "/"),
		token:   token,
		http:    &http.Client{Timeout: timeout},
	}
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
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/restart", nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("запрос перезапуска: %w", err)
	}
	defer resp.Body.Close()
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
