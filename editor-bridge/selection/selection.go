package selection

import (
	"context"
	"crypto/sha1"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

var uuid = regexp.MustCompile("^[a-f0-9]{8}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{12}$")
var photo = regexp.MustCompile("(?i)\\.(jpg|jpeg|png|tiff?|heic|dng|nef|arw|cr[23]|raf|rw2|psd)$")
var video = regexp.MustCompile("(?i)\\.(mp4|mov|mxf|m4v|braw)$")

type Client struct{ base, key string }

func (s Client) get(path string) (io.ReadCloser, error) {
	return s.request(context.Background(), "GET", "assets/"+path, nil)
}
func (s Client) request(ctx context.Context, method, path string, body io.Reader) (io.ReadCloser, error) {
	req, err := http.NewRequestWithContext(ctx, method, s.base+"/api/"+path, body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("x-api-key", s.key)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	client := http.Client{Timeout: 2 * time.Hour, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != 200 {
		resp.Body.Close()
		return nil, fmt.Errorf("asset request: %s", resp.Status)
	}
	return resp.Body, nil
}

func valid(id, name string) bool {
	return uuid.MatchString(id) && !strings.ContainsAny(name, "/\\:\t\r\n\x00") && (photo.MatchString(name) || video.MatchString(name))
}

func (s Client) Stage(root string, ids []string) error {
	return s.stage(root, ids, "")
}

func (s Client) Link(root string, ids []string, mount string) error {
	if !filepath.IsAbs(mount) {
		return os.ErrInvalid
	}
	return s.stage(root, ids, mount)
}

type assetInfo struct {
	ID, OriginalFileName, Checksum string
	Offline                        bool
	ExifInfo                       struct{ FileSizeInByte int64 }
}

func (s Client) asset(id string) (assetInfo, error) {
	var a assetInfo
	if !uuid.MatchString(id) {
		return a, os.ErrInvalid
	}
	body, err := s.get(id)
	if err != nil {
		return a, err
	}
	defer body.Close()
	if err = json.NewDecoder(io.LimitReader(body, 16<<20)).Decode(&a); err != nil {
		return a, err
	}
	if a.ID != id || !valid(id, a.OriginalFileName) {
		return a, os.ErrInvalid
	}
	return a, nil
}

func (s Client) stage(root string, ids []string, mount string) error {
	if len(ids) == 0 {
		return errors.New("provide asset IDs")
	}
	if err := os.Mkdir(root, 0700); err != nil {
		return err
	}
	complete := false
	defer func() {
		if !complete {
			os.RemoveAll(root)
		}
	}()
	var index strings.Builder
	seen := map[string]bool{}
	for i, id := range ids {
		if !uuid.MatchString(id) || seen[id] {
			return errors.New("invalid or repeated ID")
		}
		seen[id] = true
		a, err := s.asset(id)
		if err != nil {
			return referenceError(i)
		}
		rel := filepath.ToSlash(filepath.Join("Media", id, a.OriginalFileName))
		path := filepath.Join(root, rel)
		if err = os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			return err
		}
		if mount != "" {
			src, e := source(mount, id, a.OriginalFileName, a.ExifInfo.FileSizeInByte)
			if a.Offline || e != nil {
				return referenceError(i)
			}
			err = os.Symlink(src, path)
		} else {
			err = s.download(id, path, a.Checksum)
		}
		if err != nil {
			return err
		}
		fmt.Fprintf(&index, "%s\t%s\n", id, rel)
	}
	if err := os.WriteFile(filepath.Join(root, "selection.tsv"), []byte(index.String()), 0600); err != nil {
		return err
	}
	if home, e := os.UserHomeDir(); e == nil && mount == filepath.Join(home, "NAS", "UnimichUUID", "Originals") {
		if err := SyncAliases(root, s.base); err != nil {
			return err
		}
	}
	complete = true
	return nil
}

func (s Client) download(id, path, checksum string) error {
	body, err := s.get(id + "/original")
	if err != nil {
		return err
	}
	defer body.Close()
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	h := sha1.New() // 对照 Immich 原片 checksum
	n, err := io.Copy(io.MultiWriter(f, h), body)
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	if n == 0 || base64.StdEncoding.EncodeToString(h.Sum(nil)) != checksum {
		return fmt.Errorf("checksum mismatch for %s", id)
	}
	return nil
}

func Connect(base string, input io.Reader) (Client, error) {
	u, err := url.Parse(strings.TrimSuffix(base, "/"))
	if err != nil || u.Host == "" || u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" || !(u.Scheme == "https" || u.Scheme == "http" && u.Hostname() == "127.0.0.1") {
		return Client{}, errors.New("expected HTTPS origin or loopback")
	}
	key, err := io.ReadAll(io.LimitReader(input, 4096))
	if err != nil {
		return Client{}, err
	}
	s := Client{u.String(), strings.TrimSpace(string(key))}
	if s.key == "" {
		return Client{}, errors.New("missing API key")
	}

	return s, nil
}

type Selection struct {
	Root   string
	Lines  []string
	Photos []string
	Files  []string
}

func Read(root string) (Selection, error) {
	var photos, files []string
	data, err := os.ReadFile(filepath.Join(root, "selection.tsv"))
	if err != nil {
		return Selection{}, err
	}
	lines := strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
	for _, line := range lines {
		id, rel, _ := strings.Cut(line, "\t")
		name := filepath.Base(filepath.FromSlash(rel))
		if !valid(id, name) || rel != filepath.ToSlash(filepath.Join("Media", id, name)) {
			return Selection{}, errors.New("invalid selection")
		}
		path := filepath.Join(root, rel)
		if info, err := os.Stat(path); err != nil || !info.Mode().IsRegular() {
			return Selection{}, fmt.Errorf("missing asset %s", id)
		}
		files = append(files, path)
		if photo.MatchString(name) {
			photos = append(photos, path)
		}
	}
	return Selection{Root: root, Lines: lines, Photos: photos, Files: files}, nil
}

func (s Client) Origin() string { return s.base }
