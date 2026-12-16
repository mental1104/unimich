// Command editor-bridge stages an explicit Unimich selection for macOS editors.
package main

import (
	"crypto/sha1"
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

var uuid = regexp.MustCompile("^[a-f0-9]{8}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{12}$")
var photo = regexp.MustCompile("(?i)\\.(jpg|jpeg|png|tiff?|heic|dng|nef|arw|cr[23]|raf|rw2|psd)$")
var video = regexp.MustCompile("(?i)\\.(mp4|mov|mxf|m4v|braw)$")

type source struct{ base, key string }

func (s source) get(path string) (io.ReadCloser, error) {
	req, err := http.NewRequest("GET", s.base+"/api/assets/"+path, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("x-api-key", s.key)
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

func (s source) stage(root string, ids []string) error {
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
	for _, id := range ids {
		if !uuid.MatchString(id) || seen[id] {
			return errors.New("invalid or repeated ID")
		}
		seen[id] = true
		body, err := s.get(id)
		if err != nil {
			return err
		}
		var a struct{ ID, OriginalFileName, Checksum string }
		err = json.NewDecoder(io.LimitReader(body, 16<<20)).Decode(&a)
		body.Close()
		if err != nil {
			return err
		}
		if a.ID != id || !valid(id, a.OriginalFileName) {
			return fmt.Errorf("unexpected asset or unsupported filename for %s", id)
		}
		rel := filepath.Join("Media", id, a.OriginalFileName)
		path := filepath.Join(root, rel)
		if err = os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			return err
		}
		if err = s.download(id, path, a.Checksum); err != nil {
			return err
		}
		fmt.Fprintf(&index, "%s\t%s\n", id, rel)
	}
	if err := os.WriteFile(filepath.Join(root, "selection.tsv"), []byte(index.String()), 0600); err != nil {
		return err
	}
	complete = true
	return nil
}

func (s source) download(id, path, checksum string) error {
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

func selection(root string) (photos []string, lines []string, err error) {
	data, err := os.ReadFile(filepath.Join(root, "selection.tsv"))
	if err != nil {
		return nil, nil, err
	}
	lines = strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
	for _, line := range lines {
		id, rel, _ := strings.Cut(line, "\t")
		name := filepath.Base(rel)
		if !valid(id, name) || rel != filepath.Join("Media", id, name) {
			return nil, nil, errors.New("invalid selection")
		}
		path := filepath.Join(root, rel)
		if info, err := os.Stat(path); err != nil || !info.Mode().IsRegular() {
			return nil, nil, fmt.Errorf("missing asset %s", id)
		}
		if photo.MatchString(name) {
			photos = append(photos, path)
		}
	}
	return photos, lines, nil
}

func run() error {
	base := flag.String("server", "", "HTTPS server origin, reads API key from stdin")
	dir := flag.String("dir", "", "new selection directory or existing selection to reopen")
	app := flag.String("app", "", "resolve or affinity")
	flag.Parse()
	if *dir == "" || (*app != "resolve" && *app != "affinity") {
		return errors.New("specify -dir and -app resolve|affinity")
	}
	root, err := filepath.Abs(*dir)
	if err != nil {
		return err
	}
	if strings.ContainsAny(root, "\r\n") {
		return errors.New("invalid directory")
	}
	if *base != "" {
		u, err := url.Parse(strings.TrimSuffix(*base, "/"))
		if err != nil || u.Host == "" || u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" || !(u.Scheme == "https" || u.Scheme == "http" && u.Hostname() == "127.0.0.1") {
			return errors.New("expected HTTPS origin or loopback")
		}
		key, err := io.ReadAll(io.LimitReader(os.Stdin, 4096))
		if err != nil {
			return err
		}
		s := source{u.String(), strings.TrimSpace(string(key))}
		if s.key == "" {
			return errors.New("missing API key")
		}
		if err = s.stage(root, flag.Args()); err != nil {
			return err
		}
	} else if flag.NArg() != 0 {
		return errors.New("use -server for asset IDs")
	}
	photos, lines, err := selection(root)
	if err != nil {
		return err
	}
	if *app == "affinity" {
		if len(photos) == 0 {
			return errors.New("no photos in selection")
		}
		return exec.Command("open", append([]string{"-a", "Affinity"}, photos...)...).Run()
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	dirPath := filepath.Join(home, "Library/Application Support/Blackmagic Design/DaVinci Resolve/Fusion/Scripts/Utility")
	if err = install(dirPath, root, lines); err != nil {
		return err
	}
	fmt.Println("In the target bin: Workspace > Scripts > Unimich")
	return exec.Command("open", "-a", "DaVinci Resolve").Run()
}
func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

//go:embed Unimich.lua
var script string

// Resolve 的受限 Lua 环境没有 io。选片数据只嵌入字节转义的字符串常量。
func literal(value string) string {
	var out strings.Builder
	out.WriteByte('"')
	for _, b := range []byte(value) {
		fmt.Fprintf(&out, "\\%03d", b)
	}
	out.WriteByte('"')
	return out.String()
}

const marker = "-- Generated by Unimich editor-bridge\n"

func install(dir, root string, lines []string) error {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	path := filepath.Join(dir, "Unimich.lua")
	if old, err := os.ReadFile(path); err == nil {
		if !strings.HasPrefix(string(old), marker) {
			return errors.New("refusing to replace unrelated Unimich.lua")
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	var out strings.Builder
	fmt.Fprintf(&out, "%slocal root = %s\nlocal lines = {\n", marker, literal(root))
	for _, line := range lines {
		fmt.Fprintf(&out, "    %s,\n", literal(line))
	}
	out.WriteString("}\n" + script)
	f, err := os.CreateTemp(dir, "selection-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.WriteString(out.String())
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(f.Name(), path)
}
