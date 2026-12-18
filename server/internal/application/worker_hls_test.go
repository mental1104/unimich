package application

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
)

type hlsTestStore struct {
	started, deleted chan struct{}
	path             string
}

func (s hlsTestStore) StartHLS(_ context.Context, _, _ string) (domain.HLSStream, string, int, *int, error) {
	close(s.started)
	return domain.HLSStream{Width: 320, Height: 240, PacketCount: 50, TotalDuration: 2000, TimeBase: 1000, OutputFrames: 50}, s.path, 0, nil, nil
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
	store := hlsTestStore{make(chan struct{}), make(chan struct{}), filepath.Join(t.TempDir(), "test.mp4")}
	if err := os.WriteFile(store.path, []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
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

func TestHLSQSVScaleAndOrientation(t *testing.T) {
	j := hlsEncode{video: 2, variant: domain.HLSVariant{Resolution: 480, Codec: "hevc"}, stream: domain.HLSStream{Width: 3840, Height: 2160}}
	for _, tc := range []struct {
		rotation int
		suffix   string
	}{{0, ""}, {-90, ":transpose=clock"}, {90, ":transpose=cclock"}, {180, ":transpose=reversal"}} {
		j.stream.Rotation = tc.rotation
		if got := j.qsvFilter(); got != "vpp_qsv=w=854:h=480:format=nv12:async_depth=2"+tc.suffix+",setsar=1" {
			t.Fatalf("rotation %d: %s", tc.rotation, got)
		}
	}
	j.stream.Width, j.stream.Height = 240, 320
	if !strings.Contains(j.qsvFilter(), "w=240:h=320:") {
		t.Fatal("unexpected upscaling")
	}
	args := strings.Join(j.args(hlsFullQSV), " ")
	if !strings.Contains(args, "-hwaccel_output_format qsv -noautorotate -display_rotation:2 0") || strings.Contains(args, "hwupload") {
		t.Fatal(args)
	}
	j.stream.Rotation = 45
	if j.qsvFilter() != "" {
		t.Fatal("unexpected rotation accepted")
	}
}

func TestHLSBatchFallbackAndReuse(t *testing.T) {
	for _, tc := range []struct {
		name, codec, fail, want string
		preview                 bool
	}{
		{"fast", "hevc", "", "full ", false},
		{"decode unsupported", "h264", "full", "full encode ", false},
		{"device unavailable", "hevc", "full encode", "full encode cpu ", false},
		{"preview", "h264", "", "cpu ", true},
		{"av1", "av1", "", "cpu ", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			t.Setenv("FAIL_MODES", tc.fail)
			exe := filepath.Join(dir, "encoder")
			const script = `#!/bin/sh
case " $* " in
 *" -hwaccel qsv "*) mode=full;;
 *" -init_hw_device "*) mode=encode;;
 *) mode=cpu;;
esac
printf '%s ' "$mode" >> ../modes
case "$FAIL_MODES" in *"$mode"*) exit 1;; esac
echo init > init.mp4
echo segment > seg_0.m4s
`
			if err := os.WriteFile(exe, []byte(script), 0700); err != nil {
				t.Fatal(err)
			}
			j := hlsEncode{dir: dir, binary: exe, path: "/fixture", qsv: true, preview: tc.preview, count: 1, gop: 30, stream: domain.HLSStream{Width: 1920, Height: 1080}, variant: domain.HLSVariant{Codec: tc.codec, Resolution: 480}}
			slots := make(chan struct{}, 1)
			calls := 0
			for range 2 {
				if err := j.render(t.Context(), slots, func(index int) {
					if index != 0 {
						t.Fatal(index)
					}
					calls++
				}); err != nil {
					t.Fatal(err)
				}
			}
			if got, err := os.ReadFile(filepath.Join(dir, "modes")); err != nil || string(got) != tc.want || calls != 2 || len(slots) != 0 {
				t.Fatalf("modes=%q calls=%d slots=%d err=%v", got, calls, len(slots), err)
			}
		})
	}
}

func TestHLSMissingSourceRejectsSessionAndReleasesLease(t *testing.T) {
	const id = "11111111-1111-4111-8111-111111111111"
	path := filepath.Join(t.TempDir(), "source.mp4")
	for _, exists := range []bool{false, true} {
		if exists {
			if err := os.WriteFile(path, []byte("restored"), 0600); err != nil {
				t.Fatal(err)
			}
		}
		store := hlsTestStore{make(chan struct{}), make(chan struct{}), path}
		bus := make(hlsTestBus, 4)
		worker, err := NewWorkerHLS(t.Context(), store, store, bus, "", true)
		if err != nil {
			t.Fatal(err)
		}
		defer worker.Close()
		event := domain.HLSEvent{SessionID: id, OwnerID: id, AssetID: id}
		if err = worker.Handle("HlsSessionRequest", event); err != nil {
			t.Fatal(err)
		}
		want := "HlsSessionResult:error"
		if exists {
			want = "HlsSessionResult"
		}
		select {
		case got := <-bus:
			if got != want {
				t.Fatalf("got %s want %s", got, want)
			}
		case <-time.After(time.Second):
			t.Fatal("session did not respond")
		}
		if exists {
			if err = worker.Handle("HlsSessionEnd", event); err != nil {
				t.Fatal(err)
			}
		}
		select {
		case <-store.deleted:
		case <-time.After(time.Second):
			t.Fatal("lease not released")
		}
	}
}

func TestHLSMobileRetryBeforePublication(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "encoder")
	const script = `#!/bin/sh
echo attempt >> ../attempts
if [ ! -f ../seen ]; then
    echo stale > init.mp4
    touch ../seen
    exec sleep 20
fi
echo fresh > init.mp4
echo segment > seg_8.m4s
`
	if err := os.WriteFile(exe, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	j := hlsEncode{binary: exe, path: "/fixture", dir: dir, index: 8, count: 16, gop: 60, fps: 60, variant: mobileHEVC[1], stream: domain.HLSStream{Width: 3840, Height: 2160}, qsv: true}
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	calls := 0
	if err := j.render(ctx, make(chan struct{}, 1), func(i int) {
		if i != 8 {
			t.Fatal(i)
		}
		calls++
	}); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(filepath.Join(dir, "attempts"))
	initData, _ := os.ReadFile(filepath.Join(dir, "init.mp4"))
	if string(got) != "attempt\nattempt\n" || string(initData) != "fresh\n" || calls != 1 {
		t.Fatalf("attempts=%q init=%q calls=%d", got, initData, calls)
	}
}

func TestHLSFirstWaitStopsAtPublication(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "encoder")
	if err := os.WriteFile(exe, []byte("#!/bin/sh\necho init > init.mp4\necho one > seg_0.m4s\nsleep 2\necho two > seg_1.m4s\n"), 0700); err != nil {
		t.Fatal(err)
	}
	j := hlsEncode{binary: exe, path: "/fixture", dir: dir, count: 2, gop: 60, variant: mobileHEVC[0]}
	calls := 0
	published, err := j.batch(t.Context(), hlsFullQSV, func(i int) {
		if i != calls {
			t.Fatal(i)
		}
		calls++
	}, 1500*time.Millisecond)
	if !published || err != nil || calls != 2 {
		t.Fatalf("published=%t err=%v calls=%d", published, err, calls)
	}
}

func TestHLSHeartbeatCoalescing(t *testing.T) {
	protocol, err := NewHLS(nil, nil, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	id := "12345678-1234-1234-1234-123456789012"
	variant, segment := 21, 8
	e := domain.HLSEvent{SessionID: id, AssetID: id, VariantIndex: &variant, SegmentIndex: &segment}
	lease := &streamLease{event: e, requests: make(chan hlsRequest, 32)}
	w := WorkerHLS{ctx: t.Context(), protocol: protocol, sessions: map[string]*streamLease{id: lease}}
	for i := 0; i < 100; i++ {
		if err := w.Handle("HlsHeartbeat", e); err != nil {
			t.Fatal(err)
		}
	}
	if len(lease.requests) != 1 {
		t.Fatal("heartbeats consumed segment capacity")
	}
	if err := w.Handle("HlsSegmentRequest", e); err != nil {
		t.Fatal(err)
	}
	if len(lease.requests) != 2 || (<-lease.requests).name != "HlsHeartbeat" || (<-lease.requests).name != "HlsSegmentRequest" {
		t.Fatal("lost segment request")
	}
	if err := w.Handle("HlsHeartbeat", e); err != nil || len(lease.requests) != 1 {
		t.Fatal("idle lease cannot renew")
	}
}
