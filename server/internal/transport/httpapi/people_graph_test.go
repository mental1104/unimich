package httpapi

import (
	"encoding/json"
	"github.com/mental1104/immich/server/internal/domain"
	"net/http/httptest"
	"testing"
)

func TestPeopleGraphEvidence(t *testing.T) {
	e := domain.PeopleEdge{From: "00000000-0000-4000-8000-000000000001", To: "00000000-0000-4000-8000-000000000002", Kind: "time"}
	for i := range 25 {
		e.Samples = append(e.Samples, domain.PeopleSample{At: int64(i)})
	}
	for _, tc := range []struct {
		page  string
		n     int
		first int64
	}{{"1", 24, 24}, {"2", 1, 0}, {"3", 0, 0}} {
		w := httptest.NewRecorder()
		r := httptest.NewRequest("GET", "/?kind=time&from="+e.From+"&to="+e.To+"&page="+tc.page, nil)
		if err := graphEvidence(w, r, []domain.PeopleEdge{e}); err != nil {
			t.Fatal(err)
		}
		var result struct {
			Items        []domain.PeopleSample
			Total, Pages int
		}
		if json.Unmarshal(w.Body.Bytes(), &result) != nil || result.Total != 25 || result.Pages != 2 || len(result.Items) != tc.n || tc.n > 0 && result.Items[0].At != tc.first {
			t.Fatal(result)
		}
	}
}
