package httpapi

import (
	"context"
	"encoding/json"
	"github.com/mental1104/immich/server/internal/ports"
	"testing"
)

func (f *framingFixture) ScanResearch(ctx context.Context, owner string, _ ports.ResearchScope, _ []string, _, _ string, visit func([]ports.ResearchPhoto) error) error {
	if owner != "owner" {
		return visit(nil)
	}
	return visit([]ports.ResearchPhoto{{ID: framingA, Version: "v2", Aperture: "4", Shutter: "1/125", Values: map[string]any{"day": "2026-01-01", "camera": "Body", "focal": 35.0, "rating": 4.0}}})
}
func (f *framingFixture) OpenResearch(context.Context) (ports.ResearchReader, error) {
	return &httpResearchReader{}, nil
}

type httpResearchReader struct{}

func (*httpResearchReader) Close() error { return nil }
func (*httpResearchReader) Batch(context.Context, string, []ports.FramingKey) (map[string]ports.ResearchEnrichment, error) {
	return nil, nil
}
func (f *framingFixture) SavePreference(context.Context, string, ports.BlindPreference) error {
	return nil
}
func (f *framingFixture) ResearchScene(context.Context, string, string, string) ([]ports.ReviewEntry, error) {
	return nil, nil
}
func TestPhotographyHTTPAuthenticationAndValidation(t *testing.T) {
	f, _, call := framingTestServer(t, "/api/fork/photography")
	call("POST", "/query", `{"x":"focal","sort":"asc","limit":48}`, 401)
	f.permissions = []string{"asset.view"}
	call("POST", "/query", `{"x":"focal","sort":"asc","limit":48}`, 403)
	f.permissions = []string{"asset.read"}
	raw := call("POST", "/query", `{"x":"focal","sort":"asc","limit":48}`, 200)
	var r ports.ResearchResult
	if json.Unmarshal([]byte(raw), &r) != nil || r.Total != 1 || r.Valid != 1 || r.Photos[0].ID != framingA {
		t.Fatal(raw)
	}
	call("POST", "/query", `{"x":"focal;drop table asset","sort":"asc","limit":48}`, 400)
	call("POST", "/query", `{"x":"focal","sort":"asc","limit":1000}`, 400)
	call("PUT", "/preference", `{"a":{"id":"`+framingA+`","version":"v2"},"b":{"id":"`+framingC+`","version":"v1"},"winner":"`+framingA+`"}`, 403)
	f.permissions = []string{"asset.read", "asset.update"}
	call("PUT", "/preference", `{"a":{"id":"`+framingA+`","version":"v2"},"b":{"id":"`+framingC+`","version":"v1"},"winner":"`+framingA+`"}`, 204)
	call("PUT", "/preference", `{"a":{"id":"`+framingA+`","version":"old"},"b":{"id":"`+framingC+`","version":"v1"},"winner":"`+framingA+`"}`, 409)
}

func (f *framingFixture) Gear(_ context.Context, user string) (ports.Gear, error) {
	if f.gear != nil {
		return *f.gear, nil
	}
	return ports.Gear{Cameras: []ports.Camera{{Model: "Body"}}}, nil
}
func (f *framingFixture) ReplaceGear(_ context.Context, user, rev string, g ports.Gear) (bool, error) {
	if f.gear != nil && f.gear.Revision != rev {
		return false, nil
	}
	f.gear = &g
	return true, nil
}

func TestPhotographyGearPermissions(t *testing.T) {
	f, _, call := framingTestServer(t, "/api/fork/photography")
	call("GET", "/gear", "", 401)
	f.permissions = []string{"asset.read"}
	call("PUT", "/gear", `{"cameras":[]}`, 403)
	call("GET", "/candidates", "", 200)
	f.permissions = []string{"asset.read", "userPreference.update"}
	call("PUT", "/gear", `{}`, 400)
	call("PUT", "/gear", `{"cameras":[{"model":"Body","from":"2025-01-02","to":"2025-01-01"}]}`, 400)
	call("PUT", "/gear", `{"cameras":[]}`, 200)
	call("PUT", "/gear", `{"cameras":[]}`, 409)
	call("GET", "/report", "", 200)
	raw := call("POST", "/query", `{"x":"focal","sort":"asc","limit":48}`, 200)
	var r ports.ResearchResult
	if json.Unmarshal([]byte(raw), &r) != nil || r.Total != 0 || len(r.Photos) != 0 {
		t.Fatal(raw)
	}
}
