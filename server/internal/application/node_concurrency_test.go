package application

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/mental1104/immich/server/internal/ports"
)

type nodeSettings struct {
	ports.ServerInfoStore
	ports.ServerConfigEvents
	saved   json.RawMessage
	applied map[string]int
}

func (n *nodeSettings) ServerMetadata(context.Context, string) (json.RawMessage, error) {
	return n.saved, nil
}
func (n *nodeSettings) SaveServerConfig(_ context.Context, value json.RawMessage) error {
	n.saved = value
	return nil
}
func (n *nodeSettings) SetWorkerQueueConcurrency(_ context.Context, name string, limit int) error {
	n.applied[name] = limit
	return nil
}
func (n *nodeSettings) ConfigUpdated(ctx context.Context, old, current map[string]any) error {
	return (&WorkerConfigurationLifecycle{queues: n}).ConfigureQueues(ctx, current)
}

func TestNodeConcurrency(t *testing.T) {
	ctx := context.Background()
	n := &nodeSettings{applied: map[string]int{}}
	s, e := NewServerInfo(n, nil, nil, ServerEnvironment{MachineLearningURL: "http://localhost:3003"}, n)
	if e != nil {
		t.Fatal(e)
	}
	config, e := s.Configuration(ctx, "admin", false)
	if e != nil {
		t.Fatal(e)
	}
	jobs := config["job"].(map[string]any)
	if configValue(jobs, "nikonPairing", "concurrency") != float64(1) || configValue(jobs, "timelineDate", "concurrency") != float64(4) {
		t.Fatal("defaults")
	}
	for _, bad := range []float64{0, -1, 1.5} {
		jobs["nikonPairing"] = map[string]any{"concurrency": bad}
		if _, e = s.UpdateConfiguration(ctx, config); e == nil {
			t.Fatal("invalid concurrency accepted")
		}
	}
	jobs["nikonPairing"] = map[string]any{"concurrency": float64(3)}
	jobs["timelineDate"] = map[string]any{"concurrency": float64(5)}
	if _, e = s.UpdateConfiguration(ctx, config); e == nil {
		t.Fatal("exceeded global limit")
	}
	jobs["timelineDate"] = map[string]any{"concurrency": float64(2)}
	if _, e = s.UpdateConfiguration(ctx, config); e != nil {
		t.Fatal(e)
	}
	if n.applied["nikonPairing"] != 3 || n.applied["facialRecognition"] != 1 || n.applied["duplicateDetection"] != 1 {
		t.Fatal(n.applied)
	}
	delete(jobs, "nikonPairing")
	delete(jobs, "timelineDate")
	current, e := s.UpdateConfiguration(ctx, config)
	if e != nil || configValue(current, "job", "nikonPairing", "concurrency") != float64(3) || configValue(current, "job", "timelineDate", "concurrency") != float64(2) {
		t.Fatal("legacy update reset concurrency", e)
	}
}
