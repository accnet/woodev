package database

import (
	"context"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestAdminerURLPrefillsServerUserDBWithoutPassword(t *testing.T) {
	u := AdminerURL(8081, "u_myshop", "wp_myshop")
	parsed, err := url.Parse(u)
	if err != nil {
		t.Fatalf("url.Parse: %v", err)
	}
	if parsed.Host != "127.0.0.1:8081" {
		t.Fatalf("host = %q, want 127.0.0.1:8081", parsed.Host)
	}
	q := parsed.Query()
	if q.Get("server") != "mariadb" || q.Get("username") != "u_myshop" || q.Get("db") != "wp_myshop" {
		t.Fatalf("unexpected query params: %v", q)
	}
	if strings.Contains(strings.ToLower(u), "pass") {
		t.Fatalf("Adminer URL must NEVER contain password query param: %s", u)
	}
}

func TestAdminerIdleControllerTriggersAutoStop(t *testing.T) {
	var fired atomic.Int32
	ctrl := NewAdminerIdleController(60*time.Millisecond, func(context.Context) {
		fired.Add(1)
	})
	defer ctrl.Close()

	ctrl.Touch()
	time.Sleep(140 * time.Millisecond)
	if fired.Load() != 1 {
		t.Fatalf("expected idle callback to fire once, got %d", fired.Load())
	}

	// Cancel prevents firing.
	ctrl.Touch()
	ctrl.Cancel()
	time.Sleep(100 * time.Millisecond)
	if fired.Load() != 1 {
		t.Fatalf("expected cancelled timer not to fire again, got %d", fired.Load())
	}
}
