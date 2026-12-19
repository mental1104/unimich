package selection

import (
	"bytes"
	"crypto/sha1"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/jpeg"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestLightroomPublishRecovery(t *testing.T) {
	const source = "00000000-0000-4000-8000-000000000001"
	const edit = "00000000-0000-4000-8000-000000000002"
	const version = "00000000-0000-4000-8000-000000000003"
	const parent = "00000000-0000-4000-8000-000000000004"
	const path = "/api/fork/photo-edit-advice/assets/" + source
	const row = path + "/versions/" + version
	dir := filepath.Join(t.TempDir(), edit)
	if e := os.Mkdir(dir, 0700); e != nil {
		t.Fatal(e)
	}
	write := func(name string, b []byte) {
		if e := os.WriteFile(filepath.Join(dir, name), b, 0600); e != nil {
			t.Fatal(e)
		}
	}
	var img bytes.Buffer
	if e := jpeg.Encode(&img, image.NewGray(image.Rect(0, 0, 2, 2)), nil); e != nil {
		t.Fatal(e)
	}
	sum := sha1.Sum(img.Bytes())
	write("develop.json", []byte(`{"Exposure2012":1}`))
	write("result.jpg", img.Bytes())
	var versions = []lrVersion{}
	commits, drafts := 0, 0
	corrupt := true
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := "read"
		if r.URL.Path == row+"/commit" {
			key = "upload"
		}
		if r.Header.Get("x-api-key") != key {
			t.Error("wrong credential scope")
		}
		switch r.Method + " " + r.URL.Path {
		case "GET " + path:
			json.NewEncoder(w).Encode(map[string]any{"assetId": source, "versions": versions})
		case "POST " + path + "/versions":
			drafts++
			if r.FormValue("parentId") != parent || r.FormValue("editor") != "lightroom" {
				t.Error("lost metadata")
			}
			versions = append(versions, lrVersion{ID: version, AssetID: source, Editor: "lightroom", Kind: "upload", Note: r.FormValue("note"), ParentID: parent})
			w.WriteHeader(503)
		case "GET " + row + "/files/image":
			if corrupt {
				w.Write([]byte("bad"))
			} else {
				w.Write(img.Bytes())
			}
		case "POST " + row + "/commit":
			commits++
			versions[0].CommittedAt = "2026-01-01T00:00:00Z"
			w.WriteHeader(503)
		case "GET " + row:
			json.NewEncoder(w).Encode(versions[0])
		case "GET /api/assets/" + source:
			json.NewEncoder(w).Encode(assetInfo{ID: source, OriginalFileName: "photo.NEF", Checksum: "path-based"})
		case "GET /api/assets/" + version:
			json.NewEncoder(w).Encode(assetInfo{ID: version, OriginalFileName: "result.jpg", Checksum: base64.StdEncoding.EncodeToString(sum[:])})
		default:
			t.Error(r.URL.Path)
			w.WriteHeader(404)
		}
	}))
	defer server.Close()
	run := func(ok bool) {
		p, e := (Client{server.URL, "read"}).PublishLightroom(t.Context(), Client{server.URL, "upload"}, dir)
		if (e == nil) != ok || ok && p.Version != version {
			t.Fatalf("%+v %v", p, e)
		}
	}
	run(false)
	site := digest([]byte(server.URL))
	write("manifest.json", []byte(fmt.Sprintf(`{"source":%q,"edit":%q,"parent":%q,"style":"test","site":%q,"catalog":"test.lrcat","extension":"nef","export":{"format":"JPEG"}}`, source, edit, parent, site)))
	write("done", []byte(edit))
	run(false)
	write("request", []byte(site+"\ntest.lrcat\n"+source+".nef\n"+edit+"\nsettings"))
	run(false)
	run(false)
	if commits != 0 {
		t.Fatal("committed corrupt JPEG")
	}
	corrupt = false
	read := func(name string) string {
		b, e := os.ReadFile(filepath.Join(dir, name))
		if e != nil {
			t.Fatal(e)
		}
		return digest(b)
	}
	approve := func(sha string) string {
		b, e := json.Marshal(map[string]string{"edit": edit, "source": source, "sourceSHA1": sha, "jpegSHA256": read("result.jpg"), "manifestSHA256": read("manifest.json"), "developSHA256": read("develop.json")})
		if e != nil {
			t.Fatal(e)
		}
		write("approved", b)
		return digest(b)
	}
	picker := func(marker, confirm string, ok bool) {
		p, e := (Client{server.URL, "read"}).PickerLightroom(t.Context(), filepath.Dir(dir), edit, marker, confirm)
		if (e == nil) != ok || ok && p.Version != version {
			t.Fatalf("picker %+v %v", p, e)
		}
	}
	write("started", []byte(edit))
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	mount := filepath.Join(home, "NAS", "UnimichUUID", "Originals")
	if e := os.MkdirAll(mount, 0700); e != nil {
		t.Fatal(e)
	}
	picker(approve(fmt.Sprintf("%x", sum)), "", false)
	if e := os.WriteFile(filepath.Join(mount, source+".nef"), img.Bytes(), 0400); e != nil {
		t.Fatal(e)
	}
	wrong := approve("0000000000000000000000000000000000000000")
	picker(wrong, "", false)
	marker := approve(fmt.Sprintf("%x", sum))
	picker(wrong, "", false)
	picker(marker, version, false)
	picker(marker, "", true)
	picker(marker, "", true)
	if commits != 0 {
		t.Fatal("picker committed without publisher")
	}
	run(false)
	picker(marker, parent, false)
	picker(marker, version, true)
	picker(marker, "", true)
	run(true)
	run(true)
	write("develop.json", []byte(`{"Exposure2012":2}`))
	run(false)
	if drafts != 1 || commits != 1 {
		t.Fatal(drafts, commits)
	}
}
