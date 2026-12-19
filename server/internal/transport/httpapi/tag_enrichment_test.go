package httpapi

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/mental1104/immich/server/internal/application"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
)

type ruleRecorder struct {
	ports.TagStore
	calls int
}

func (f *ruleRecorder) OwnedTagIDs(_ context.Context, owner string, ids []string) ([]string, error) {
	if owner == "owner" && ids[0] == "eccbc87e-4b5c-4e2e-8830-8fd9f2a7baf3" {
		return ids, nil
	}
	return nil, nil
}
func (f *ruleRecorder) PreviewTagRule(_ context.Context, owner string, d domain.TagRuleDraft, save bool) (domain.TagRulePreview, error) {
	f.calls++
	return domain.TagRulePreview{}, nil
}
func TestTagEnrichmentHTTP(t *testing.T) {
	f := &exploreRecorder{}
	store := &ruleRecorder{}
	s := Server{identity: application.NewIdentity(f, nil, nil, nil), tags: application.NewTags(store, nil, nil, nil)}
	r := chi.NewRouter()
	s.tagRoutes(r)
	perms := []string{"userPreference.read", "tag.read", "asset.view", "asset.read", "asset.statistics"}
	body := `{"name":"Test","tagId":"eccbc87e-4b5c-4e2e-8830-8fd9f2a7baf3","conditions":{"mediaType":"image"}}`
	for _, tc := range []struct {
		permissions []string
		body, path  string
		code        int
	}{
		{nil, body, "/preview", 401}, {perms[:4], body, "/preview", 403}, {perms, body, "", 403},
		{perms, strings.Replace(body, "eccb", "1234", 1), "/preview", 400},
		{perms, strings.Replace(body, `"mediaType":"image"`, `"anyOf":[{"isArchive":true}]`, 1), "/preview", 400},
		{perms, strings.Replace(body, `"name"`, `"autoTag":true,"history":true,"name"`, 1), "/preview", 400},
		{perms, strings.Replace(body, `"name"`, `"autoTag":true,"name"`, 1), "/preview", 403},
		{append(perms, "tag.asset"), strings.Replace(body, `"name"`, `"autoTag":true,"name"`, 1), "/preview", 200},
		{perms, body, "/preview", 200},
	} {
		f.permissions = tc.permissions
		req := httptest.NewRequest("POST", "/api/fork/tag-rules"+tc.path, strings.NewReader(tc.body))
		if tc.permissions != nil {
			req.Header.Set("x-api-key", "test")
		}
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		if w.Code != tc.code {
			t.Fatal(tc, w.Code, w.Body.String())
		}
	}
	if store.calls != 2 {
		t.Fatal(store.calls)
	}
}
