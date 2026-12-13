package httpapi

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/mental1104/immich/server/internal/application"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
)

type geoFillRecorder struct {
	ports.IdentityStore
	ports.GeodataStore
	permissions  []string
	owner, batch string
	query        ports.GeoFillQuery
	heatBounds   *ports.GeoHeatBounds
	changed      int
}

func (p *geoFillRecorder) APIKeyByHash(context.Context, []byte) (domain.APIKey, error) {
	return domain.APIKey{UserID: "viewer", Permissions: p.permissions}, nil
}
func (p *geoFillRecorder) UserByID(_ context.Context, id string) (domain.User, error) {
	return domain.User{ID: id}, nil
}
func (p *geoFillRecorder) CountryName(context.Context, string, bool) (*string, error) {
	return nil, nil
}
func (p *geoFillRecorder) ReverseGeodataCity(context.Context, float64, float64) (domain.GeodataCity, error) {
	return domain.GeodataCity{Name: "Example"}, nil
}
func (p *geoFillRecorder) GeoFillList(_ context.Context, owner string, q ports.GeoFillQuery) (ports.GeoFillPage, error) {
	p.owner, p.query = owner, q
	return ports.GeoFillPage{Items: []ports.GeoFillPhoto{}}, nil
}
func (p *geoFillRecorder) GeoFillOptions(_ context.Context, owner string) (ports.GeoFillOptions, error) {
	p.owner = owner
	return ports.GeoFillOptions{Years: []int{2026}, Cameras: []string{"camera"}}, nil
}
func (p *geoFillRecorder) GeoFillHeat(_ context.Context, owner string, b *ports.GeoHeatBounds) ([]ports.GeoHeatPoint, error) {
	p.owner, p.heatBounds = owner, b
	return []ports.GeoHeatPoint{{ID: "sample", Latitude: -1, Longitude: 179, Count: 3}}, nil
}
func (p *geoFillRecorder) ConfirmGeoFill(_ context.Context, owner, batch string, ids []string, lat, lon float64, location domain.GeodataLocation) error {
	if location.City == nil || *location.City != "Example" || lat != 0 || lon != -88 || len(ids) != 1 {
		return invalidBody()
	}
	p.owner, p.batch = owner, batch
	p.changed++
	return nil
}
func (p *geoFillRecorder) UndoGeoFill(_ context.Context, owner, batch string, ids []string) error {
	if p.batch != batch || p.owner != owner {
		return &domain.Fault{Kind: domain.Conflict, Message: "Changed"}
	}
	p.changed--
	return nil
}

func TestGeoFillRoutes(t *testing.T) {
	const id = "ac113731-2978-467e-b450-ba71986f1011"
	const selection = `{"ids":["` + id + `"],"latitude":0,"longitude":-88}`
	p := &geoFillRecorder{permissions: []string{"asset.read"}}
	server := Server{identity: application.NewIdentity(p, nil, nil, nil), geoFill: application.NewGeoFill(p, application.NewGeodata(p, p))}
	routes := chi.NewRouter()
	routes.Use(jsonBodyGuard)
	server.geoFillRoutes(routes)
	call := func(path, body string, want int) string {
		t.Helper()
		method := "GET"
		if body != "" {
			method = "POST"
		}
		r := httptest.NewRequest(method, "/api/fork/geo-fill"+path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		if p.permissions != nil {
			r.Header.Set("x-api-key", "test")
		}
		w := httptest.NewRecorder()
		routes.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s %s: %d %s, want %d", method, path, w.Code, w.Body.String(), want)
		}
		if want < 300 && w.Header().Get("Cache-Control") != "private, no-store" {
			t.Fatal("location response may be cached")
		}
		return w.Body.String()
	}
	call("/options", "", 200)
	if p.owner != "viewer" {
		t.Fatal("owner mismatch")
	}
	p.owner = ""
	var heat struct {
		Items []ports.GeoHeatPoint `json:"items"`
	}
	if err := json.Unmarshal([]byte(call("/heat?west=170.5&south=-2&east=-175&north=3", "", 200)), &heat); err != nil ||
		p.owner != "viewer" || p.heatBounds == nil || *p.heatBounds != (ports.GeoHeatBounds{West: 170.5, South: -2, East: -175, North: 3}) ||
		len(heat.Items) != 1 || heat.Items[0] != (ports.GeoHeatPoint{ID: "sample", Latitude: -1, Longitude: 179, Count: 3}) {
		t.Fatal(err, p.owner, p.heatBounds, heat)
	}
	call("/heat", "", 200)
	if p.heatBounds != nil {
		t.Fatal("frequent places should not use viewport bounds")
	}
	call("/heat?west=-180&south=-90&east=180&north=90", "", 200)
	for _, q := range []string{
		"west=10", "west=bad&south=0&east=30&north=1", "west=-181&south=0&east=0&north=1",
		"west=0&south=-91&east=180&north=1", "west=0&south=1&east=2&north=1", "west=1&south=0&east=1&north=2",
		"west=180&south=0&east=-180&north=1", "west=NaN&south=0&east=2&north=1", "west=0&south=0&east=2&north=Inf",
		"west=0&west=1&south=0&east=2&north=1", "owner=other", "west=0&south=0&east=2&north=1&owner=other",
	} {
		call("/heat?"+q, "", 400)
	}
	call("?camera=X&year=2026&albumId="+id, "", 200)
	if p.query.Camera != "X" || p.query.Mode != "missing" || p.query.Year != 2026 || p.query.AlbumID != id {
		t.Fatal(p.query)
	}
	call("?mode=references&from=2026-12-10T16:00:00Z&until=2026-12-13T16:00:00Z", "", 200)
	if p.query.Until.Sub(p.query.From).Hours() != 72 {
		t.Fatal(p.query)
	}
	for _, q := range []string{"?mode=references", "?mode=references&from=2026-01-01T00:00:00Z&until=2026-12-31T00:00:00Z", "?year=0", "?mode=any", "?albumId=bad", "?until=x"} {
		call(q, "", 400)
	}
	call("/confirm", selection, 403)
	p.permissions = []string{"asset.update"}
	call("/heat", "", 403)
	call("/undo", "{}", 403)
	p.permissions = []string{"asset.read", "asset.update"}
	call("/embed", "{}", 403)
	p.permissions = append(p.permissions, "asset.upload")
	call("/embed", `{"id":"`+id+`"}`, 400)
	for _, input := range []string{`{}`, `{"ids":["` + id + `"],"longitude":0}`, `{"ids":["` + id + `"],"latitude":90.1,"longitude":0}`, `{"ids":["` + id + `","` + id + `"],"latitude":0,"longitude":-88}`, `{"ids":[],"latitude":0,"longitude":0}`} {
		call("/confirm", input, 400)
	}
	var got struct {
		Batch string `json:"batch"`
	}
	if json.Unmarshal([]byte(call("/confirm", selection, 200)), &got) != nil || !validID(got.Batch) || got.Batch != p.batch || p.changed != 1 {
		t.Fatal(got, p.changed)
	}
	call("/undo", `{"ids":["`+id+`"],"batch":"`+id+`"}`, 409)
	call("/undo", `{"ids":["`+id+`"],"batch":"`+got.Batch+`"}`, 204)
	if p.changed != 0 {
		t.Fatal("undo failed")
	}
	p.permissions = nil
	call("/heat", "", 401)
	call("", "", 401)
	call("/confirm", selection, 401)
}
