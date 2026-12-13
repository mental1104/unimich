package storage

import (
	"context"
	"image"
	"image/jpeg"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/mental1104/immich/server/internal/ports"
)

func TestTimelineMicrosoftPhoto(t *testing.T) {
	tool := os.Getenv("TIMELINE_TEST_EXIFTOOL")
	if tool == "" {
		t.Skip("set TIMELINE_TEST_EXIFTOOL to run ExifTool integration")
	}
	files, err := NewWorkerTimelineFiles(&MediaFiles{}, tool)
	if err != nil {
		t.Fatal(err)
	}
	for _, ext := range []string{".jpg", ".png"} {
		t.Run(ext, func(t *testing.T) {
			dir, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(dir, "photo"+ext)
			f, err := os.Create(path)
			if err != nil {
				t.Fatal(err)
			}
			im := image.NewRGBA(image.Rect(0, 0, 16, 16))
			if ext == ".jpg" {
				err = jpeg.Encode(f, im, nil)
			} else {
				err = png.Encode(f, im)
			}
			if err != nil {
				t.Fatal(err)
			}
			if err = f.Close(); err != nil {
				t.Fatal(err)
			}
			xmp := filepath.Join(dir, "test.xmp")
			write := func(extra string) {
				t.Helper()
				xml := `<x:xmpmeta xmlns:x="adobe:ns:meta/"><rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#"><rdf:Description rdf:about="" xmlns:MicrosoftPhoto="http://ns.microsoft.com/photo/1.0/" MicrosoftPhoto:Rating="75" ` + extra + `/></rdf:RDF></x:xmpmeta>`
				if err := os.WriteFile(xmp, []byte(xml), 0600); err != nil {
					t.Fatal(err)
				}
				if out, err := exec.Command(tool, "-xmp<="+xmp, "-overwrite_original", path).CombinedOutput(); err != nil {
					t.Fatalf("%s %v", out, err)
				}
			}
			ctx := context.Background()
			write("")
			if _, err := files.ReadWorkerTimelineTags(ctx, xmp, true); err == nil {
				t.Fatal("sidecar warning accepted")
			}
			tags, err := files.ReadWorkerTimelineTags(ctx, path, false)
			if err != nil || tags["ExifTool:Warning"] != timelineMicrosoftWarning || len(tags["warnings"].([]any)) != 0 {
				t.Fatal(err, tags)
			}
			plan, err := files.PrepareWorkerTimelineFile(ctx, path, "sample", ports.WorkerTimelineDate{"instant": "2026-01-02T00:00:00Z", "timeZone": "Asia/Shanghai"}, filepath.Join(dir, "backup"))
			if err != nil {
				t.Fatal(err)
			}
			for _, p := range []string{path, plan.Backup} {
				if got, err := files.WorkerTimelineChecksum(ctx, p); err != nil || got != plan.BeforeChecksum {
					t.Fatal("source or backup changed")
				}
			}
			if plan.BeforeChecksum == plan.AfterChecksum {
				t.Fatal("stage was not updated")
			}
			write(`xmlns:dc="http://purl.org/dc/elements/1.1" dc:format="test"`)
			tags, err = files.ReadWorkerTimelineTags(ctx, path, false)
			if err == nil && len(tags["warnings"].([]any)) == 0 {
				t.Fatal("second warning ignored")
			}
		})
	}
}

func TestTimelineIFDWarning(t *testing.T) {
	const stage = "/path/to/stage.png"
	first := "Warning: [minor] Fixed incorrect URI for xmlns:MicrosoftPhoto - /path/to/stage.png\nError: [minor] IFD0 pointer references previous IFD0 directory - /path/to/stage.png\n"
	second := "Warning: IFD0 pointer references previous IFD0 directory - /path/to/stage.png\n"
	for _, tc := range []struct {
		message string
		retry   bool
	}{{first, false}, {second, true}} {
		if !timelineIFDWarning(tc.message, stage, tc.retry) || timelineIFDWarning(tc.message, stage, !tc.retry) || timelineIFDWarning(tc.message, stage+"x", tc.retry) || timelineIFDWarning(tc.message+"Warning: unrelated\n", stage, tc.retry) || timelineIFDWarning("", stage, tc.retry) {
			t.Fatal("unexpected warning policy")
		}
	}
}

func TestTimelineMakerPreservation(t *testing.T) {
	before := map[string]any{"rawMakerNotes": []byte{0, 1, 2}}
	if !timelineMetadataPreserved(before, before, false) {
		t.Fatal("identical maker data rejected")
	}
	for _, after := range []map[string]any{{}, {"rawMakerNotes": []byte{0, 2, 1}}} {
		if timelineMetadataPreserved(before, after, false) {
			t.Fatal("lost or modified maker data accepted")
		}
	}
}

func TestTimelineJPEGWithHEICName(t *testing.T) {
	tool := os.Getenv("TIMELINE_TEST_EXIFTOOL")
	if tool == "" {
		t.Skip("requires ExifTool")
	}
	files, err := NewWorkerTimelineFiles(&MediaFiles{}, tool)
	if err != nil {
		t.Fatal(err)
	}
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "photo.HEIC")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if err = jpeg.Encode(f, image.NewRGBA(image.Rect(0, 0, 16, 16)), nil); err != nil {
		t.Fatal(err)
	}
	if err = f.Close(); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	plan, err := files.PrepareWorkerTimelineFile(ctx, path, "sample", ports.WorkerTimelineDate{"instant": "2026-01-02T00:00:00Z", "timeZone": "Asia/Shanghai"}, filepath.Join(dir, "backup"))
	if err != nil {
		t.Fatal(err)
	}
	dates, err := files.OriginalDates(ctx, []string{path, plan.Stage})
	if err != nil || dates[path] != "" || dates[plan.Stage] != "2026:01:02 08:00:00" {
		t.Fatal("batch EXIF mismatch", err, dates)
	}
	if filepath.Ext(plan.Stage) != ".jpg" || filepath.Ext(plan.Backup) != ".HEIC" || plan.BeforeChecksum == plan.AfterChecksum {
		t.Fatal("invalid stage or backup")
	}
	for _, p := range []string{path, plan.Backup} {
		if got, e := files.WorkerTimelineChecksum(ctx, p); e != nil || got != plan.BeforeChecksum {
			t.Fatal("source or backup changed")
		}
	}
}

func TestTimelineNoticePolicy(t *testing.T) {
	for _, w := range []string{"Error rebuilding maker notes (may be corrupt)", "Invalid XMP", "Bad EXIF date", timelineMicrosoftWarning + " extra", ""} {
		if NonDateWarning(w) {
			t.Fatal(w)
		}
	}
	if !NonDateWarning(timelineMicrosoftWarning) || !NonDateWarning("IPTCDigest is not current. XMP may be out of sync") {
		t.Fatal("unrelated field blocked")
	}
}

func TestTimelineIncrementalTools(t *testing.T) {
	tool := os.Getenv("TIMELINE_TEST_EXIFTOOL")
	if tool == "" {
		t.Skip("ExifTool needed")
	}
	if _, err := os.Stat("/usr/local/bin/exiv2"); err != nil {
		t.Skip("worker Exiv2 needed")
	}
	files, err := NewWorkerTimelineFiles(&MediaFiles{}, tool)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	file := filepath.Join(dir, "test.jpg")
	f, err := os.Create(file)
	if err != nil {
		t.Fatal(err)
	}
	if err = jpeg.Encode(f, image.NewRGBA(image.Rect(0, 0, 32, 32)), nil); err != nil {
		t.Fatal(err)
	}
	if err = f.Close(); err != nil {
		t.Fatal(err)
	}
	const d = "2025:01:02 12:34:56"
	if err = exec.Command(tool, "-overwrite_original", "-EXIF:DateTimeOriginal="+d, file).Run(); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if files.QuickOriginalDate(ctx, file) != d {
		t.Fatal("incremental date")
	}
	xmp := filepath.Join(dir, "test.xmp")
	if err = os.WriteFile(xmp, []byte(`<x:xmpmeta xmlns:x="adobe:ns:meta/"><rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#"><rdf:Description rdf:about="" xmlns:MicrosoftPhoto="http://ns.microsoft.com/photo/1.0/" MicrosoftPhoto:Rating="75"/></rdf:RDF></x:xmpmeta>`), 0600); err != nil {
		t.Fatal(err)
	}
	if err = exec.Command(tool, "-xmp<="+xmp, "-overwrite_original", file).Run(); err != nil {
		t.Fatal(err)
	}
	if files.QuickOriginalDate(ctx, file) != "" {
		t.Fatal("XMP fast path")
	}
	notes := files.dateNotices(ctx, file, d)
	if len(notes) != 1 || notes[0] != timelineMicrosoftWarning {
		t.Fatal("notice lost", notes)
	}
	if files.dateNotices(ctx, file, "2024:01:01 00:00:00") != nil {
		t.Fatal("different date accepted")
	}
}

func TestTimelineStageExtension(t *testing.T) {
	for _, tc := range []struct{ ext, kind, want string }{
		{".HEIC", "JPEG", ".jpg"}, {".png", "JPEG", ".jpg"}, {".jpg", "PNG", ".png"}, {".JPEG", "JPEG", ".JPEG"}, {".PNG", "PNG", ".PNG"},
	} {
		if got := timelineStageExtension(tc.ext, tc.kind); got != tc.want {
			t.Fatal(tc, got)
		}
	}
}

func TestTimelineMakerNotice(t *testing.T) {
	for w, want := range map[string]bool{
		"[minor] Bad MakerNotes directory":               true,
		"[minor] Bad format (18) for MakerNotes entry 0": true,
		"Bad MakerNotes directory":                       false,
		"[minor] Bad MakerNotes directory extra":         false,
		"[minor] Bad format (18) for ExifIFD entry 0":    false,
	} {
		if timelineMakerNotice.MatchString(w) != want || NonDateWarning(w) {
			t.Errorf("unexpected warning classification %q", w)
		}
	}
}
