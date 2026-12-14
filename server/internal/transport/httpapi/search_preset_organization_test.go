package httpapi

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/mental1104/immich/server/internal/domain"
)

func TestPresetOrganization(t *testing.T) {
	for _, raw := range []string{"", "true", "false", "null", "0", `"false"`, "{}"} {
		body := `{"name":"Album","conditions":{"isFavorite":true}`
		if raw != "" {
			body += `,"countsAsOrganized":` + raw
		}
		input, err := presetInput(httptest.NewRequest("PATCH", "/", strings.NewReader(body+"}")))
		if raw != "" && raw != "true" && raw != "false" {
			if err == nil {
				t.Errorf("accepted %s", raw)
			}
			continue
		}
		if err != nil || string(input.Conditions) != `{"isFavorite":true}` {
			t.Fatalf("unexpected input %+v: %v", input, err)
		}
		if (raw == "") != (input.CountsAsOrganized == nil) || (raw != "" && *input.CountsAsOrganized != (raw == "true")) {
			t.Fatalf("incorrect organization flag for %q", raw)
		}
		dto := presetDTO(domain.SearchPreset{Conditions: input.Conditions, CountsAsOrganized: input.CountsAsOrganized})
		out, err := json.Marshal(dto)
		if err != nil || (raw == "") == strings.Contains(string(out), "countsAsOrganized") {
			t.Fatalf("incorrect response %s: %v", out, err)
		}
	}
	for _, raw := range []string{`{"countsAsOrganized":false}`, `{"anyOf":[{"countsAsOrganized":false,"isFavorite":true}]}`} {
		if _, err := presetConditions([]byte(raw)); err == nil {
			t.Errorf("accepted organization as a condition: %s", raw)
		}
	}
}
