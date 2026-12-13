package history

import "testing"

func TestExivFields(t *testing.T) {
	const valid = "Exif.Photo.DateTimeOriginal  Ascii  20  2024:02:29 12:34:56\n"
	const zone = "Exif.Photo.OffsetTimeOriginal Ascii 7 +08:00\n"
	if d, z, ok := exivFields([]byte(zone+valid), true); !ok || d != "2024:02:29 12:34:56" || z != "+08:00" {
		t.Fatal("date and offset")
	}
	for _, v := range []string{"", valid + valid, zone, valid + "warning", "Xmp.exif.DateTimeOriginal Ascii 20 2024:02:29 12:34:56", "Exif.Photo.DateTimeOriginal Ascii 20 2023:02:29 12:34:56", "Exif.Photo.DateTimeOriginal Ascii 19 2024:02:29 12:34:56"} {
		if _, _, ok := exivFields([]byte(v), false); ok {
			t.Fatal("ambiguous or invalid date")
		}
	}
	if _, _, ok := exivFields([]byte(valid), true); ok {
		t.Fatal("missing offset")
	}
}
