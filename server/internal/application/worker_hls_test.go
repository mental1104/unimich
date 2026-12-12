package application

import (
	"context"
	"testing"
	"time"

	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
)

type hlsTestStore struct{ started, deleted chan struct{} }

func (s hlsTestStore) StartHLS(_ context.Context, _, _ string) (domain.HLSStream, string, int, *int, error) {
	close(s.started)
	return domain.HLSStream{Width: 320, Height: 240, PacketCount: 50, TotalDuration: 2000, TimeBase: 1000, OutputFrames: 50}, "/test.mp4", 0, nil, nil
}
func (s hlsTestStore) RenewHLS(context.Context, string, string) error { return nil }
func (s hlsTestStore) DeleteWorkerHLSSession(context.Context, string) error {
	close(s.deleted)
	return nil
}
func (s hlsTestStore) HLSDirectory(string, string, int) (string, error) { return "", nil }
func (s hlsTestStore) RemoveWorkerHLSSessionDirectory(context.Context, ports.WorkerExpiredHLSSession) error {
	return nil
}

type hlsTestBus chan string

func (b hlsTestBus) HLSResult(_ context.Context, name string, e domain.HLSEvent) error {
	if e.Error != nil {
		name += ":error"
	}
	b <- name
	return nil
}

func TestWorkerHLSRejectsInvalidRequestsAndReleasesLease(t *testing.T) {
	bus := make(hlsTestBus, 16)
	store := hlsTestStore{make(chan struct{}), make(chan struct{})}
	w, err := NewWorkerHLS(t.Context(), store, store, bus, "", false)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	e := domain.HLSEvent{SessionID: "../../invalid"}
	if w.Handle("HlsSessionRequest", e) == nil {
		t.Fatal("invalid session accepted")
	}
	const id = "11111111-1111-4111-8111-111111111111"
	e = domain.HLSEvent{SessionID: id, OwnerID: id, AssetID: id}
	check := func(name string) {
		t.Helper()
		select {
		case result := <-bus:
			if result != name {
				t.Fatalf("got %s, want %s", result, name)
			}
		case <-time.After(time.Second):
			t.Fatalf("missing %s", name)
		}
	}
	send := func(name string) {
		t.Helper()
		if err := w.Handle(name, e); err != nil {
			t.Fatal(err)
		}
	}
	send("HlsSessionRequest")
	check("HlsSessionResult")
	send("HlsSessionRequest")
	check("HlsSessionResult")
	variant, index := 0, 2
	e.VariantIndex = &variant
	e.SegmentIndex = &index
	send("HlsSegmentRequest")
	check("HlsInitResult:error")
	check("HlsSegmentResult:error")
	e.AssetID = "22222222-2222-4222-8222-222222222222"
	send("HlsSegmentRequest")
	check("HlsInitResult:error")
	check("HlsSegmentResult:error")
	send("HlsSessionEnd")
	check("HlsSessionEnd")
	select {
	case <-store.deleted:
	default:
		t.Fatal("lease still present")
	}
}
