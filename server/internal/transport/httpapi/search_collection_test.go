package httpapi

import (
	"github.com/mental1104/immich/server/internal/domain"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCollectionInvalidScopes(t *testing.T) {
	for _, body := range []string{`{}`, `{"page":1,"albumIds":[]}`, `{"page":1,"excludedIds":["invalid"]}`, `{"page":1,"rules":[{"query":"test"}]}`, `{"page":1,"rules":[{"filter":{"invalid":{}}}]}`, `{"page":1,"albumIds":["ed2ac309-bb72-46d5-b572-b7bd09a4ebcc"],"rules":[{}]}`} {
		r := httptest.NewRequest("POST", "/api/fork/search/collection", strings.NewReader(body))
		if err := new(Server).searchCollection(httptest.NewRecorder(), r, domain.Actor{}); err == nil {
			t.Fatal(body)
		}
	}
}
