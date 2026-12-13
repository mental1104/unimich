package storage

import "testing"

func TestVideoTags(t *testing.T) {
	for _, tc := range []struct {
		json          string
		present, fail bool
	}{
		{`[{"File:FileType":"MOV","Keys:CreationDate":"2023:01:02 10:20:00+08:00"}]`, true, false},
		{`[{"File:FileType":"MP4","System:FileModifyDate":"2022:01:01 12:00:00","QuickTime:CreateDate":"0000:00:00 00:00:00"}]`, false, false},
		{`[{"File:FileType":"MP4","QuickTime:CreateDate":"2023:02:29 00:00:00"}]`, false, false},
		{`[{"File:FileType":"MP4","ExifTool:Warning":"truncated"}]`, false, true},
		{`[]`, false, true},
	} {
		got, e := videoTags([]byte(tc.json))
		if got != tc.present || (e != nil) != tc.fail {
			t.Fatal(got, e)
		}
	}
}
