package capture

import (
	"bytes"
	"encoding/binary"
	"hash/crc32"
	"maps"
	"reflect"
	"strings"
	"testing"
)

func TestSnapshotAllowlist(t *testing.T) {
	const secret = "untrusted text"
	tags := map[string]any{
		"GPSLatitude": secret, "SerialNumber": secret, "SourceFile": secret, "ImageDescription": secret,
		"Make": "NIKON CORPORATION", "Model": secret, "WhiteBalance": secret,
		"WhiteBalanceFineTune": "1 " + secret, "PictureControlName": secret, "FocusMode": secret,
		"ShootingMode": secret + ", Auto ISO", "AFPointsUsed": "A2," + secret,
		"XMP-exif:WhiteBalance": "Manual", "IFD1:MeteringMode": "Spot", "Nikon:Copy1:Other:WhiteBalance": "Auto",
		"Nikon:Copy0:WhiteBalance": "Auto", "ExifIFD:ExposureCompensation": int32(0),
		"Nikon:FocusResult": strings.Repeat("X", 10000),
	}
	before := maps.Clone(tags)
	want, err := Snapshot(map[string]any{"Make": "Nikon", "ShootingMode": "Auto ISO", "ExposureCompensation": int64(0)})
	if err != nil {
		t.Fatal(err)
	}
	for range 50 {
		b, err := Snapshot(tags)
		if err != nil || !bytes.Equal(want, b) || bytes.Contains(b, []byte(secret)) || !maps.Equal(tags, before) {
			t.Fatal("snapshot mutated input or included unsafe fields")
		}
	}
	if len(whitelist) > 255 || len(tagIDs) != len(whitelist) {
		t.Fatal("duplicate or overflowing tag ID")
	}
	names := TagNames()
	seen := map[string]bool{}
	for _, k := range names {
		if k == "" || seen[k] || strings.ContainsAny(k, ":-\r\n") || strings.Contains(k, "GPS") || strings.Contains(k, "Serial") {
			t.Fatalf("invalid option %q", k)
		}
		seen[k] = true
	}
	names[0] = "changed"
	if !seen["Make"] || !seen["Model"] || !seen["AFPointsUsed"] || !seen["ColorTemperature"] || !seen["SubjectArea"] || TagNames()[0] == "changed" {
		t.Fatal("unsafe tag names")
	}
}

func TestSnapshotIntegrity(t *testing.T) {
	for _, tags := range []map[string]any{nil, {"Error": "bad"}, {"ExifTool:Error": "bad"}} {
		if b, err := Snapshot(tags); b != nil || err == nil {
			t.Fatal("unread source treated as empty")
		}
	}
	if !reflect.DeepEqual(parsed(t, map[string]any{}), Result{}) {
		t.Fatal("unexpected empty result")
	}
	b, err := Snapshot(map[string]any{"ExposureCompensation": "-1/3"})
	if err != nil {
		t.Fatal(err)
	}
	b[len(b)-1] ^= 1
	wrap := func(s string) []byte {
		data := []byte(header + s)
		return binary.BigEndian.AppendUint32(data, crc32.ChecksumIEEE(data))
	}
	for _, bad := range [][]byte{nil, b, []byte(header), make([]byte, maxSize+1), wrap("\x01"), wrap("\xff\x00\x01x"), wrap("\x01\x00\x00"),
		wrap("\x01\x00\x03x"), wrap("\x01\x00\x04text"), wrap("\x01\x00\x05Apple\x01\x00\x05Apple")} {
		if got, err := Parse(bad); err == nil || !reflect.DeepEqual(got, Result{}) {
			t.Fatal("corrupt data accepted")
		}
	}
}

func FuzzParse(f *testing.F) {
	b, _ := Snapshot(map[string]any{"Make": "Apple", "AFStable": "No", "ExposureCompensation": "0"})
	f.Add(b)
	f.Add([]byte{})
	f.Fuzz(func(t *testing.T, b []byte) {
		if r, err := Parse(b); err != nil && !reflect.DeepEqual(r, Result{}) {
			t.Fatal("partial corrupted result")
		}
	})
}
