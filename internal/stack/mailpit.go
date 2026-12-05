package stack

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"
)

// MailpitURL returns the user-facing local URL for Mailpit's web inbox.
func MailpitURL(port int) string {
	if port <= 0 {
		port = 8025
	}
	return fmt.Sprintf("http://localhost:%d", port)
}

// MailpitAddress represents an email address in Mailpit's /api/v1/messages response.
type MailpitAddress struct {
	Name    string `json:"Name"`
	Address string `json:"Address"`
}

// MailpitMessage is a summary record returned by Mailpit's HTTP API.
type MailpitMessage struct {
	ID      string           `json:"ID"`
	From    MailpitAddress   `json:"From"`
	To      []MailpitAddress `json:"To"`
	Subject string           `json:"Subject"`
	Snippet string           `json:"Snippet"`
	Created time.Time        `json:"Created"`
}

// MailpitMessagesResponse wraps the /api/v1/messages JSON payload.
type MailpitMessagesResponse struct {
	Total    int              `json:"total"`
	Unread   int              `json:"unread"`
	Count    int              `json:"count"`
	Messages []MailpitMessage `json:"messages"`
}

// MailpitClient queries a local Mailpit HTTP API (MAIL-01).
type MailpitClient struct {
	BaseURL string
	HTTP    *http.Client
}

// NewMailpitClient constructs a MailpitClient targeting baseURL (e.g., "http://127.0.0.1:8025").
func NewMailpitClient(baseURL string) *MailpitClient {
	return &MailpitClient{
		BaseURL: strings.TrimRight(baseURL, "/"),
		HTTP: &http.Client{
			Timeout: 5 * time.Second,
		},
	}
}

// ListMessages fetches captured messages from Mailpit's /api/v1/messages endpoint.
func (c *MailpitClient) ListMessages(ctx context.Context) (MailpitMessagesResponse, error) {
	var out MailpitMessagesResponse
	httpClient := c.HTTP
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 5 * time.Second}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.BaseURL+"/api/v1/messages", nil)
	if err != nil {
		return out, err
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return out, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return out, fmt.Errorf("mailpit api status %d", resp.StatusCode)
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return out, err
	}
	return out, nil
}
