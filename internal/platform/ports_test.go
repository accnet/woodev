package platform

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strings"
	"testing"

	"github.com/accnet/woodev/internal/core"
)

func TestSuggestPortsWithSimulatedBusyDefaults(t *testing.T) {
	busy := map[int]bool{
		8080: true, // HTTP default busy -> should pick 8081
		8443: true, // HTTPS default busy -> should pick 8444
		8025: true, // Mailpit default busy -> should pick 8026
	}
	plan := SuggestPortsWithProbe(context.Background(), func(p int) bool {
		return !busy[p]
	})

	if plan.HTTP != 8081 {
		t.Errorf("HTTP = %d, want 8081", plan.HTTP)
	}
	if plan.HTTPS != 8444 {
		t.Errorf("HTTPS = %d, want 8444", plan.HTTPS)
	}
	if plan.Mailpit != 8026 {
		t.Errorf("Mailpit = %d, want 8026", plan.Mailpit)
	}
	// Adminer default is 8081, which HTTP just took -> must NOT collide, should pick 8083!
	if plan.Adminer != 8083 {
		t.Errorf("Adminer = %d, want 8083 (avoiding HTTP 8081 collision)", plan.Adminer)
	}
	if plan.Panel != 7070 {
		t.Errorf("Panel = %d, want 7070", plan.Panel)
	}
}

func TestCheckPortsBeforeStartDetectsRealOccupiedSocket(t *testing.T) {
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	busyPort := ln.Addr().(*net.TCPAddr).Port

	err = CheckPortsBeforeStart(context.Background(), map[string]int{
		"http": busyPort,
	}, nil)
	if !errors.Is(err, core.ErrConflict) {
		t.Fatalf("expected ErrConflict for busy port %d, got %v", busyPort, err)
	}
	if !strings.Contains(err.Error(), fmt.Sprintf("port %d", busyPort)) {
		t.Errorf("error %q missing busy port number %d", err.Error(), busyPort)
	}
}
