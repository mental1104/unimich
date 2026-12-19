package selection

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime/multipart"
	"net/http"
	"path/filepath"
	"strings"
	"time"
)

// 使用工作台现有的本人图片版本接口。这里只能创建草稿，提交由独立上传凭据完成。
func (s Client) DraftVersion(ctx context.Context, source, filename string, image io.Reader, lightroom bool) (string, error) {
	note := "Affinity"
	if lightroom {
		note = "Lightroom Classic"
	}
	return s.draftVersion(ctx, source, filename, image, "other", note, "")
}
func (s Client) draftVersion(ctx context.Context, source, filename string, image io.Reader, editor, note, parent string) (string, error) {
	if !uuid.MatchString(source) || filepath.Base(filename) != filename || strings.ContainsAny(filename, "\r\n\\\"\x00") || len(filename) > 255 || !photo.MatchString(filename) && !strings.HasSuffix(strings.ToLower(filename), ".webp") {
		return "", errors.New("invalid photo version")
	}
	var buf bytes.Buffer
	form := multipart.NewWriter(&buf)
	if err := form.WriteField("editor", editor); err != nil {
		return "", err
	}
	if parent != "" {
		if err := form.WriteField("parentId", parent); err != nil {
			return "", err
		}
	}
	if err := form.WriteField("note", note); err != nil {
		return "", err
	}
	file, err := form.CreateFormFile("file", filename)
	if err != nil {
		return "", err
	}
	const limit = 32 << 20
	n, err := io.Copy(file, io.LimitReader(image, limit+1))
	if err != nil || n == 0 || n > limit {
		return "", errors.New("invalid image size")
	}
	if err = form.Close(); err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, "POST", s.base+"/api/fork/photo-edit-advice/assets/"+source+"/versions", &buf)
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", form.FormDataContentType())
	req.Header.Set("x-api-key", s.key)
	client := http.Client{Timeout: 3 * time.Minute, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	var version struct{ ID, AssetID, Kind string }
	if res.StatusCode != 201 || json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&version) != nil || !uuid.MatchString(version.ID) || version.ID == source || version.AssetID != source || version.Kind != "upload" {
		return "", errors.New("version unavailable")
	}
	return version.ID, nil
}

func (s Client) VersionCommitted(ctx context.Context, source, version string) (bool, error) {
	if !uuid.MatchString(source) || !uuid.MatchString(version) {
		return false, errors.New("invalid version")
	}
	body, err := s.request(ctx, "GET", "fork/photo-edit-advice/assets/"+source+"/versions/"+version, nil)
	if err != nil {
		return false, err
	}
	defer body.Close()
	var row struct {
		ID, AssetID, Kind string
		CommittedAt       *string
	}
	if json.NewDecoder(io.LimitReader(body, 4<<20)).Decode(&row) != nil || row.ID != version || row.AssetID != source || row.Kind != "upload" {
		return false, errors.New("version mismatch")
	}
	return row.CommittedAt != nil && *row.CommittedAt != "", nil
}
