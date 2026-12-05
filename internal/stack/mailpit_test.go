package stack

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestMailpitURLAndClientListMessages(t *testing.T) {
	if got := MailpitURL(0); got != "http://localhost:8025" {
		t.Fatalf("MailpitURL(0) = %q", got)
	}
	if got := MailpitURL(18025); got != "http://localhost:18025" {
		t.Fatalf("MailpitURL(18025) = %q", got)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/messages" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"total":1,"unread":1,"count":1,"messages":[{"ID":"m1","From":{"Address":"wordpress@shop.localhost"},"To":[{"Address":"admin@shop.localhost"}],"Subject":"[Shop] Password Reset","Snippet":"Reset link"}]}`))
	}))
	defer srv.Close()

	client := NewMailpitClient(srv.URL)
	resp, err := client.ListMessages(context.Background())
	if err != nil {
		t.Fatalf("ListMessages: %v", err)
	}
	if resp.Total != 1 || len(resp.Messages) != 1 {
		t.Fatalf("unexpected messages: %+v", resp)
	}
	if resp.Messages[0].Subject != "[Shop] Password Reset" {
		t.Fatalf("subject = %q", resp.Messages[0].Subject)
	}
}
