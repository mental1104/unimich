package selection

import (
	"bytes"
	"context"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image/jpeg"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

type LightroomReceipt struct {
	Origin   string `json:"origin"`
	Source   string `json:"source"`
	Edit     string `json:"edit"`
	Version  string `json:"version"`
	JPEG     string `json:"jpegSHA256"`
	Develop  string `json:"developSHA256"`
	Manifest string `json:"manifestSHA256"`
}

func digest(b []byte) string { return fmt.Sprintf("%x", sha256.Sum256(b)) }

func readProjectFile(dir, name string, limit int64) ([]byte, error) {
	path := filepath.Join(dir, name)
	if info, e := os.Lstat(path); e != nil || !info.Mode().IsRegular() {
		return nil, fmt.Errorf("invalid project file: %s", name)
	}
	f, e := os.Open(path)
	if e != nil {
		return nil, e
	}
	defer f.Close()
	b, e := io.ReadAll(io.LimitReader(f, limit+1))
	if e != nil {
		return nil, e
	}
	if len(b) == 0 || int64(len(b)) > limit {
		return nil, fmt.Errorf("invalid size: %s", name)
	}
	return b, nil
}

// 先完成写入并同步，再独占创建最终文件。并发执行者不能覆盖已发布的回执。
func seal(dir, name string, value LightroomReceipt) error {
	f, e := os.CreateTemp(dir, ".lrpublish-*")
	if e != nil {
		return e
	}
	defer os.Remove(f.Name())
	e = json.NewEncoder(f).Encode(value)
	if e == nil {
		e = f.Sync()
	}
	if ce := f.Close(); e == nil {
		e = ce
	}
	if e != nil {
		return e
	}
	return os.Link(f.Name(), filepath.Join(dir, name))
}

type lrVersion struct{ ID, AssetID, Editor, Note, ParentID, Kind, CommittedAt string }

func (s Client) lookup(ctx context.Context, path string, p LightroomReceipt, note, parent string) (lrVersion, error) {
	var history struct {
		AssetID  string
		Versions []lrVersion
	}
	var found lrVersion
	b, e := s.request(ctx, "GET", path, nil)
	if e != nil {
		return found, e
	}
	defer b.Close()
	if json.NewDecoder(io.LimitReader(b, 16<<20)).Decode(&history) != nil || history.AssetID != p.Source || history.Versions == nil {
		return found, errors.New("invalid version history")
	}
	for _, v := range history.Versions {
		if !strings.HasPrefix(v.Note, "LR "+p.Edit+" ") {
			continue
		}
		if found.ID != "" || v.Note != note || v.Editor != "lightroom" || v.Kind != "upload" || v.ParentID != parent || v.AssetID != p.Source || !uuid.MatchString(v.ID) || v.ID == p.Source {
			return found, errors.New("edit identity conflict")
		}
		found = v
	}
	return found, nil
}

// PublishLightroom 只提交通过工作台原字节校验的草稿，断线后用编辑 ID 找回，不重发未知结果的上传。
func (s Client) PublishLightroom(ctx context.Context, publisher Client, dir string) (LightroomReceipt, error) {
	if publisher.base != s.base {
		return LightroomReceipt{}, errors.New("different sites")
	}
	return s.publishLightroom(ctx, dir, &publisher, "", "")
}

// PickerLightroom 的首次调用只创建或找回草稿；上传凭据只在签名的 Mac 应用中使用。
// 再次调用带回已提交的固定版本 ID，只核验，不补建草稿。
func (s Client) PickerLightroom(ctx context.Context, root, edit, approval, confirm string) (LightroomReceipt, error) {
	if !uuid.MatchString(edit) || len(approval) != 64 || confirm != "" && !uuid.MatchString(confirm) {
		return LightroomReceipt{}, errors.New("invalid annual request")
	}
	dir := filepath.Join(root, edit)
	if st, e := os.Lstat(dir); e != nil || !st.IsDir() {
		return LightroomReceipt{}, errors.New("invalid edit directory")
	}
	return s.publishLightroom(ctx, dir, nil, approval, confirm)
}

func (s Client) checkApproval(dir string, p LightroomReceipt, approval, extension string) error {
	b, e := readProjectFile(dir, "approved", 4096)
	var a struct{ Source, Edit, SourceSHA1, JpegSHA256, DevelopSHA256, ManifestSHA256 string }
	if e != nil || digest(b) != approval || json.Unmarshal(b, &a) != nil || a.Source != p.Source || a.Edit != p.Edit || a.JpegSHA256 != p.JPEG || a.ManifestSHA256 != p.Manifest || a.DevelopSHA256 != p.Develop {
		return errors.New("approval mismatch")
	}
	started, e := readProjectFile(dir, "started", 64)
	if e != nil || string(started) != p.Edit {
		return errors.New("missing Lightroom start")
	}
	if _, e = os.Lstat(filepath.Join(dir, "error")); !os.IsNotExist(e) {
		return errors.New("Lightroom error present")
	}
	asset, e := s.asset(p.Source)
	if e != nil {
		return fmt.Errorf("source API: %w", e)
	}
	// 外部图库的 checksum 可能由路径生成，审片摘要必须对照 Lightroom 使用的 UUID 只读原片。
	if asset.ID != p.Source || !strings.EqualFold(filepath.Ext(asset.OriginalFileName), "."+extension) || !photo.MatchString("."+extension) || strings.ContainsAny(extension, "./\\") {
		return errors.New("source API identity or format mismatch")
	}
	sha, e := hex.DecodeString(a.SourceSHA1)
	if e != nil || len(sha) != sha1.Size {
		return errors.New("invalid approved source digest")
	}
	home, e := os.UserHomeDir()
	if e != nil {
		return e
	}
	path := filepath.Join(home, "NAS", "UnimichUUID", "Originals", p.Source+"."+extension)
	info, e := os.Lstat(path)
	if e != nil || !info.Mode().IsRegular() {
		return errors.New("UUID original is not mounted")
	}
	f, e := os.Open(path)
	if e != nil {
		return errors.New("cannot open UUID original")
	}
	defer f.Close()
	h := sha1.New()
	n, e := io.Copy(h, f)
	if e != nil || n == 0 || n != info.Size() || asset.ExifInfo.FileSizeInByte > 0 && asset.ExifInfo.FileSizeInByte != n {
		return errors.New("UUID original read or size mismatch")
	}
	if !bytes.Equal(sha, h.Sum(nil)) {
		return errors.New("UUID original SHA-1 does not match approval")
	}
	return nil
}

func (s Client) publishLightroom(ctx context.Context, dir string, publisher *Client, approval, confirm string) (LightroomReceipt, error) {
	p := LightroomReceipt{Origin: s.base}
	if info, e := os.Stat(filepath.Join(dir, "done")); e != nil || !info.Mode().IsRegular() {
		return p, errors.New("Lightroom export incomplete")
	}
	m, e := readProjectFile(dir, "manifest.json", 1<<20)
	if e != nil {
		return p, e
	}
	var data struct {
		Source, Edit, Parent, Style, Site, Catalog, Extension string
		Export                                                map[string]any
	}
	if json.Unmarshal(m, &data) != nil || !uuid.MatchString(data.Source) || !uuid.MatchString(data.Edit) || data.Edit != filepath.Base(filepath.Clean(dir)) || data.Style == "" || len(data.Export) == 0 || data.Parent != "" && !uuid.MatchString(data.Parent) {
		return p, errors.New("invalid Lightroom manifest")
	}
	done, e := readProjectFile(dir, "done", 64)
	if e != nil || string(done) != data.Edit || data.Site != digest([]byte(s.base)) {
		return p, errors.New("different picker site or completed edit")
	}
	request, e := readProjectFile(dir, "request", 32<<20)
	prefix := strings.Join([]string{data.Site, data.Catalog, data.Source + "." + data.Extension, data.Edit, ""}, "\n")
	if e != nil || !bytes.HasPrefix(request, []byte(prefix)) {
		return p, errors.New("Lightroom request mismatch")
	}
	d, e := readProjectFile(dir, "develop.json", 16<<20)
	if e != nil {
		return p, e
	}
	var settings map[string]any
	if json.Unmarshal(d, &settings) != nil || len(settings) == 0 {
		return p, errors.New("missing develop settings")
	}
	img, e := readProjectFile(dir, "result.jpg", 32<<20)
	if e != nil {
		return p, e
	}
	if _, e = jpeg.DecodeConfig(bytes.NewReader(img)); e != nil {
		return p, e
	}
	p.Source, p.Edit, p.JPEG, p.Manifest, p.Develop = data.Source, data.Edit, digest(img), digest(m), digest(d)
	if publisher == nil {
		if e = s.checkApproval(dir, p, approval, data.Extension); e != nil {
			return p, e
		}
	}
	var prev LightroomReceipt
	b, e := os.ReadFile(filepath.Join(dir, "receipt.json"))
	if e == nil {
		if json.Unmarshal(b, &prev) != nil || !uuid.MatchString(prev.Version) {
			return p, errors.New("invalid receipt")
		}
		p.Version = prev.Version
		if p != prev {
			return p, errors.New("project changed after publication")
		}
	} else if !os.IsNotExist(e) {
		return p, e
	}
	note := "LR " + p.Edit + " " + digest([]byte(p.JPEG+p.Manifest+p.Develop))
	path := "fork/photo-edit-advice/assets/" + p.Source
	v, e := s.lookup(ctx, path, p, note, data.Parent)
	if e != nil {
		return p, e
	}
	if p.Version != "" && v.ID != p.Version {
		return p, errors.New("published version missing or changed")
	}
	if confirm != "" && (v.ID != confirm || v.CommittedAt == "") {
		return p, errors.New("unconfirmed picker commit")
	}
	if v.ID == "" {
		if e = seal(dir, "draft-intent.json", p); e != nil {
			return p, fmt.Errorf("verify prior draft before retry: %w", e)
		}
		id, e := s.draftVersion(ctx, p.Source, "LR-"+p.Edit+".jpg", bytes.NewReader(img), "lightroom", note, data.Parent)
		if e != nil {
			return p, e
		}
		v, e = s.lookup(ctx, path, p, note, data.Parent)
		if e != nil {
			return p, e
		}
		if v.ID != id {
			return p, errors.New("draft not confirmed")
		}
	}
	p.Version = v.ID
	path += "/versions/" + v.ID
	if v.CommittedAt == "" {
		body, e := s.request(ctx, "GET", path+"/files/image", nil)
		if e != nil {
			return p, e
		}
		imageBytes, e := io.ReadAll(io.LimitReader(body, 32<<20+1))
		body.Close()
		if e != nil || !bytes.Equal(imageBytes, img) {
			return p, errors.New("draft JPEG mismatch")
		}
		if publisher == nil {
			return p, nil
		}
		req, e := http.NewRequestWithContext(ctx, "POST", s.base+"/api/"+path+"/commit", nil)
		if e != nil {
			return p, e
		}
		req.Header.Set("x-api-key", publisher.key)
		client := http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
		resp, e := client.Do(req)
		if e != nil {
			return p, e
		}
		resp.Body.Close()
		if resp.StatusCode != 201 {
			return p, fmt.Errorf("commit: %s", resp.Status)
		}
	}
	ok, e := s.VersionCommitted(ctx, p.Source, v.ID)
	if e != nil {
		return p, e
	}
	if !ok {
		return p, errors.New("pending commit")
	}
	a, e := s.asset(v.ID)
	if e != nil {
		return p, e
	}
	checksum := sha1.Sum(img)
	if a.Checksum != base64.StdEncoding.EncodeToString(checksum[:]) {
		return p, errors.New("committed asset checksum mismatch")
	}
	if prev.Version == "" {
		e = seal(dir, "receipt.json", p)
	}
	return p, e
}
