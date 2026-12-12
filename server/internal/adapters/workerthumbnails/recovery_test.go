package workerthumbnails

import "testing"

func TestEmptyContainer(t *testing.T) {
	for _, tt := range []struct {
		probe          string
		empty, invalid bool
	}{
		{`{"format":{"nb_streams":0,"format_name":"mov,mp4"}}`, true, false},
		{`{"format":{"nb_streams":1,"format_name":"mov,mp4"}}`, false, false},
		{`{"format":{"format_name":"mov,mp4"}}`, false, true},
		{`{"format":{"nb_streams":0}}`, false, true},
		{"bad", false, true},
	} {
		got, err := emptyContainer([]byte(tt.probe))
		if got != tt.empty || (err != nil) != tt.invalid {
			t.Errorf("%s %v %v", tt.probe, got, err)
		}
	}
}
