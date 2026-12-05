package docker

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"strings"
	"testing"

	"github.com/accnet/woodev/internal/core"
)

func TestManagedFiltersAlwaysIncludeWoodevLabel(t *testing.T) {
	f := managedFilters("woodev-test-123")
	if !strings.Contains(f, "dev.woodev.managed=true") {
		t.Errorf("filter missing managed label: %s", f)
	}
	if !strings.Contains(f, "com.docker.compose.project=woodev-test-123") {
		t.Errorf("filter missing project label: %s", f)
	}
}

func TestUnreachableSocketReturnsErrExternal(t *testing.T) {
	c := NewClient("/tmp/nonexistent-woodev-docker-test.sock")
	err := c.Ping(context.Background())
	if err == nil {
		t.Fatal("expected error for nonexistent socket")
	}
	if !errors.Is(err, core.ErrExternal) {
		t.Errorf("expected ErrExternal, got %v", err)
	}
}

func TestDemuxDockerStream(t *testing.T) {
	var wire bytes.Buffer
	writeFrame := func(stream byte, data string) {
		hdr := [8]byte{stream, 0, 0, 0}
		binary.BigEndian.PutUint32(hdr[4:], uint32(len(data)))
		wire.Write(hdr[:])
		wire.WriteString(data)
	}
	writeFrame(1, "hello stdout\n")
	writeFrame(2, "warn stderr\n")

	var out, errBuf bytes.Buffer
	if err := demuxDockerStream(&wire, &out, &errBuf); err != nil {
		t.Fatalf("demuxDockerStream: %v", err)
	}
	if out.String() != "hello stdout\n" || errBuf.String() != "warn stderr\n" {
		t.Errorf("got stdout=%q stderr=%q", out.String(), errBuf.String())
	}
}

func TestFakeEngineRespectsManagedLabel(t *testing.T) {
	f := &FakeEngine{
		Containers: []ContainerSummary{
			{ID: "1", Labels: map[string]string{ManagedLabelKey: ManagedLabelValue, ProjectLabelKey: "p1"}},
			{ID: "2", Labels: map[string]string{"app": "saas"}},
		},
	}
	got, err := f.ListContainers(context.Background(), "p1")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].ID != "1" {
		t.Fatalf("expected only managed container 1, got %+v", got)
	}
}
