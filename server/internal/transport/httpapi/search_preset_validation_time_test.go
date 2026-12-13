package httpapi

import "testing"

func TestPresetCaptureTime(t *testing.T) {
	for _, body := range []string{
		`{"takenAfter":"2026-10-01","takenBefore":"2026-10-02"}`,
		`{"takenAfter":"2026-10-01T12:20:37+08:00","takenBefore":"2026-10-02T17:13:48+08:00"}`,
		`{"takenAfter":"2026-10-07T00:55:43+08:00","takenBefore":"2026-10-06T16:55:43Z"}`,
	} {
		if _, err := presetConditions([]byte(body)); err != nil {
			t.Errorf("rejected %s", body)
		}
	}
	for _, body := range []string{
		`{"takenAfter":"2026-10-07T24:00:00+08:00"}`,
		`{"takenBefore":"2026-10-07T00:01:60Z"}`,
		`{"takenBefore":"2026-10-07T00:01:02"}`,
		`{"takenAfter":"2026-10-07T00:55:44+08:00","takenBefore":"2026-10-06T16:55:43Z"}`,
	} {
		if _, err := presetConditions([]byte(body)); err == nil {
			t.Errorf("accepted %s", body)
		}
	}
}

func TestTravelPresetGeo(t *testing.T) {
	for circle, ok := range map[string]bool{"[30,118,3500]": true, "[-90,-180,1]": true, "[91,0,1]": false, "[0,-181,1]": false, "[0,0,0]": false, "[null,0,5]": false, "[30,118]": false} {
		_, e := presetConditions([]byte(`{"geo":` + circle + `}`))
		b, err := parseSearchBranch([]byte(`{"forkGeo":{"within":`+circle+`},"takenAt":{"gte":"2026-10-07T00:55:43+08:00"}}`), true)
		if (e == nil) != ok || (err == nil) != ok || ok && len(b.Conditions) != 2 {
			t.Errorf("circle %s: %v %v", circle, e, err)
		}
	}
}
