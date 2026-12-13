package main

import (
	"bytes"
	"context"
	"encoding/json"
	"github.com/mental1104/immich/server/internal/history"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestHistoryPair(t *testing.T) {
	h := helper{}
	got := h.process(context.Background(), history.Pair, []byte(`[{"ID":"1","OriginalFileName":"a.dng","OriginalPath":"/x/a.dng","Model":"a","FNumber":2,"Iso":50},{"ID":"2","OriginalFileName":"a.jpg","OriginalPath":"/x/a.jpg","Model":"a","FNumber":2,"Iso":50},{"ID":"3","OriginalFileName":"b.jpg"}]`))
	if !bytes.Equal(got, []byte{1, 0}) {
		t.Fatalf("pair %v", got)
	}
}
func TestHistoryStage(t *testing.T) {
	tool := os.Getenv("UNIMICH_TEST_TOOL")
	if tool == "" {
		t.Skip("requires ExifTool")
	}
	h := helper{root: t.TempDir(), binary: tool}
	b, e := os.ReadFile("../../internal/adapters/storage/worker_timeline_date_exif_args.json")
	var args struct{ Date []string }
	if e != nil || json.Unmarshal(b, &args) != nil {
		t.Fatal("missing arguments")
	}
	h.args = args.Date
	for _, suffix := range []string{".jpg", ".png"} {
		path := filepath.Join(h.root, "original"+suffix)
		var img bytes.Buffer
		im := image.NewRGBA(image.Rect(0, 0, 128, 128))
		for x := range 128 {
			for y := range 128 {
				im.Set(x, y, color.RGBA{byte(x), byte(y), 85, 255})
			}
		}
		if suffix == ".jpg" {
			jpeg.Encode(&img, im, nil)
			if len(h.process(context.Background(), history.Preview, img.Bytes())) == 0 {
				t.Fatal("preview")
			}
		} else {
			png.Encode(&img, im)
		}
		if e = os.WriteFile(path, img.Bytes(), 0600); e != nil {
			t.Fatal(e)
		}
		read, _ := history.Image(path, nil)
		if !json.Valid(h.process(context.Background(), history.ReadDate, read)) {
			t.Fatal("read", suffix)
		}
		req, _ := history.Image(path, []string{"2022:01:02 12:34:56", "+08:00", "urn:immich:timeline-date:v1:fixture"})
		out := h.process(context.Background(), history.WriteDate, req)
		if len(out) == 0 || bytes.Equal(out, img.Bytes()) {
			t.Fatal("write", suffix)
		}
		if got := h.process(context.Background(), history.AuditDate, out); string(got) != "\x012022:01:02 12:34:56" {
			t.Fatal("audit", suffix)
		}
		if got := h.process(context.Background(), history.AuditDate, img.Bytes()); len(got) != 1 || got[0] != 1 {
			t.Fatal("missing", suffix)
		}
		if got := h.process(context.Background(), history.AuditDate, make([]byte, history.AuditPrefix+1)); got != nil {
			t.Fatal("oversize")
		}
		preserved, _ := history.Image(path, []string{"2022:01:02 12:34:56", "+08:00", "urn:immich:timeline-date:v1:fixture", history.PreserveXMP})
		copyData := h.process(context.Background(), history.WriteDate, preserved)
		if len(copyData) == 0 || bytes.Contains(copyData, []byte("exif:DateTimeOriginal")) {
			t.Fatal("unexpected XMP date", suffix)
		}
		if src, _ := os.ReadFile(path); !bytes.Equal(src, img.Bytes()) {
			t.Fatal("source changed")
		}
		xmp := filepath.Join(h.root, "test.xmp")
		xml := `<x:xmpmeta xmlns:x="adobe:ns:meta/"><rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#"><rdf:Description rdf:about="" xmlns:MicrosoftPhoto="http://ns.microsoft.com/photo/1.0/" MicrosoftPhoto:Rating="75" /></rdf:RDF></x:xmpmeta>`
		if err := os.WriteFile(xmp, []byte(xml), 0600); err != nil {
			t.Fatal(err)
		}
		if err := exec.Command(tool, "-xmp<="+xmp, "-overwrite_original", path).Run(); err != nil {
			t.Fatal(err)
		}
		req, _ = history.Image(path, []string{"2022:01:02 12:34:56", "+08:00", "urn:immich:timeline-date:v1:fixture", history.MicrosoftWarning})
		if len(h.process(context.Background(), history.WriteDate, req)) == 0 {
			t.Fatal("MicrosoftPhoto", suffix)
		}
		if result := h.process(context.Background(), history.WriteDate, []byte("{\"Ext\":\"/../x.jpg\"}\nX")); len(result) != 0 {
			t.Fatal("invalid path")
		}
	}
}
