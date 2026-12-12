package postgres

import (
	"context"
	"fmt"
	"testing"
	"time"
)

func TestPhotoEvidence(t *testing.T) {
	now := time.Unix(1700000000, 12000000)
	camera := "camera"
	f := 2.8
	iso := int32(100)
	a := photo{ID: "a", OriginalFileName: "IMG_08.DNG", OriginalPath: "/a/a", DateTimeOriginal: &now, Model: &camera, FNumber: &f, Iso: &iso}
	b := a
	b.ID = "b"
	b.OriginalFileName = "IMG_08.JPG"
	check := func(name, want string, x, y photo) {
		t.Helper()
		if got := comparePair(x, y); got != want || comparePair(y, x) != want {
			t.Fatalf("%s: %s want %s", name, got, want)
		}
	}
	check("missing lens allowed", "raw", a, b)
	a.OriginalFileName = "IMG_08.NEF"
	check("nikon", "raw", a, b)
	other := a
	other.Model = nil
	other.FNumber = nil
	other.Iso = nil
	check("absent is not equal", "review", other, b)
	other = a
	delta := now.Add(time.Second)
	other.DateTimeOriginal = &delta
	check("clock skew", "visual", other, b)
	other = a
	other.OriginalPath = "/raw/a"
	check("separate folders", "visual", other, b)
	other = a
	other.OriginalFileName = "IMG_09.NEF"
	check("two raws", "", other, a)
	other = a
	f2 := 4.0
	other.FNumber = &f2
	check("aperture conflict", "review", other, b)
	other = a
	other.Visibility = "archive"
	check("visibility", "", other, b)
	other = a
	other.LibraryId = &camera
	check("library", "", other, b)
	other = a
	other.IsExternal = true
	check("source", "", other, b)
	other = a
	other.StackId = &camera
	second := b
	second.StackId = &camera
	check("existing stacks", "", other, second)
	other = a
	other.OriginalFileName = "IMG_08-Edit-2.TIFF"
	check("export", "visual", other, b)
	other.OriginalFileName = "IMG_09.JPG"
	check("burst", "review", other, b)
	other.OriginalFileName = "other.tiff"
	check("renamed export with subsecond evidence", "visual", other, b)
	other.Model = nil
	b.Model = nil
	other.FNumber = nil
	b.FNumber = nil
	check("same-time screenshots", "", other, b)
	other.OriginalFileName = "IMG_08.PNG"
	check("screenshot conversion", "visual", other, b)
	other.FileSHA256 = make([]byte, 32)
	b.FileSHA256 = make([]byte, 32)
	check("duplicates", "", other, b)
}
func TestPhotoVisual(t *testing.T) {
	var a, b photoGrid
	if visuallySame(a, b) {
		t.Fatal("flat images")
	}
	for y := range a {
		for x := range a[y] {
			for c := range 3 {
				a[y][x][c] = float64((x*23 + y*27) % 220)
				b[y][x][c] = a[y][x][c] + 1
			}
		}
	}
	if !visuallySame(a, b) {
		t.Fatal("minor recompression")
	}
	b[3][4][0] += 100
	if visuallySame(a, b) {
		t.Fatal("changed region")
	}
}
func TestPhotoPreview(t *testing.T) {
	now := time.Now()
	camera := "x"
	var rows []photo
	for i := range 42 {
		for _, ext := range []string{"nef", "jpg"} {
			name := fmt.Sprintf("file%d.%s", i, ext)
			stamp := now.Add(time.Duration(i) * time.Minute)
			rows = append(rows, photo{ID: name, OriginalFileName: name, OriginalPath: "/a/" + name, Model: &camera, DateTimeOriginal: &stamp})
		}
	}
	p, e := previewPairs(context.Background(), rows, 40)
	if e != nil || p.Candidates != 42 || len(p.Items) != 2 || p.Checked != 84 {
		t.Fatal(p, e)
	}
}
