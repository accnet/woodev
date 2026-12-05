package stack

import (
	"context"
	"fmt"
	"net"
	"strings"
	"testing"

	"github.com/accnet/woodev/internal/jobs"
)

func TestStartStackFailsCleanlyWhenPortGrabbedBeforeUp(t *testing.T) {
	paths, _, eng, _, _, mgr := newTestStackEnv(t)

	// Hold an ephemeral TCP port simulating a port race right before StartStack.
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	busyPort := ln.Addr().(*net.TCPAddr).Port

	// Pick free ports for the other services so ONLY HTTP port conflicts.
	free1, _ := net.Listen("tcp4", "127.0.0.1:0")
	httpsPort := free1.Addr().(*net.TCPAddr).Port
	_ = free1.Close()
	free2, _ := net.Listen("tcp4", "127.0.0.1:0")
	mailpitPort := free2.Addr().(*net.TCPAddr).Port
	_ = free2.Close()

	id, err := mgr.StartStack(context.Background(), Spec{
		WorkspaceDir: paths.Root,
		HTTPPort:     busyPort,
		HTTPSPort:    httpsPort,
		MailpitPort:  mailpitPort,
	}, "test")
	if err != nil {
		t.Fatal(err)
	}
	j, err := eng.Wait(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	if j.Status != jobs.StatusFailed {
		t.Fatalf("expected failed job on port race, got %s", j.Status)
	}
	if j.ErrorCode != "conflict" || !strings.Contains(j.ErrorMessage, fmt.Sprintf("port %d", busyPort)) {
		t.Errorf("unexpected error: code=%q msg=%q", j.ErrorCode, j.ErrorMessage)
	}
}
