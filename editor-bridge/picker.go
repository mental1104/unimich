package main

import (
	"bufio"
	"crypto/rand"
	"crypto/sha256"
	"embed"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/mental1104/unimich/editor-bridge/selection"
)

//go:embed picker/*
var files embed.FS

func servePicker(client selection.Client, root, app string, browser bool) error {
	if err := os.MkdirAll(root, 0700); err != nil {
		return err
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return err
	}
	defer listener.Close()
	host := listener.Addr().String()
	prefix := "/" + rand.Text() + "/"
	server := http.Server{Handler: picker(client, root, app, host, prefix, handoff, client.ResolveRoot), ReadHeaderTimeout: 5 * time.Second, IdleTimeout: time.Minute}
	return launchPicker("http://"+host+prefix, browser, &server, func() error { return server.Serve(listener) })
}

func picker(client selection.Client, root, app, host, prefix string, send func(string, string) error, resolveRoot func() (string, error)) http.Handler {
	mux := http.NewServeMux()
	var active sync.Mutex
	var seen sync.Map
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		data, _ := files.ReadFile("picker/index.html")
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write(data)
	})
	mux.Handle("GET /picker/", http.FileServerFS(files))
	mux.HandleFunc("GET /origin", func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, client.Origin()) })
	mux.HandleFunc("GET /library-root", func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, root) })
	mux.HandleFunc("GET /target", func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, app) })
	mux.HandleFunc("POST /connection", func(w http.ResponseWriter, r *http.Request) {
		if _, err := resolveRoot(); err != nil {
			http.Error(w, err.Error(), 503)
			return
		}
		fmt.Fprint(w, "ok")
	})
	mux.HandleFunc("GET /album-directory", func(w http.ResponseWriter, r *http.Request) {
		directory, err := client.Directory(r.Context())
		if err != nil {
			http.Error(w, "相簿不可用，请检查 album.read 权限", 502)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(directory)
	})
	mux.HandleFunc("GET /albums", func(w http.ResponseWriter, r *http.Request) {
		albums, err := client.Albums(r.Context())
		if err != nil {
			http.Error(w, "相簿不可用，请检查 album.read 权限", 502)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(albums)
	})
	mux.HandleFunc("POST /search", func(w http.ResponseWriter, r *http.Request) {
		var filter selection.Filter
		if json.NewDecoder(http.MaxBytesReader(w, r.Body, 16384)).Decode(&filter) != nil {
			http.Error(w, "筛选条件无效", 400)
			return
		}
		target := r.Header.Get("X-Unimich-Target")
		if target == "lightroom" || target == "affinity" || (target == "" && app == "affinity") {
			filter.Type = "IMAGE"
		}
		results, err := client.Search(r.Context(), filter)
		if err != nil {
			http.Error(w, "检索失败，请检查网络、搜索服务和 asset.read 权限", 502)
			return
		}
		for _, item := range results.Items {
			if item.Supported {
				seen.Store(item.ID, item)
			}
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(results)
	})
	mux.HandleFunc("GET /sources/{id}", func(w http.ResponseWriter, r *http.Request) {
		result, err := client.Sources(r.Context(), r.PathValue("id"))
		if err != nil || len(result.Items) == 0 {
			http.Error(w, "没有可查看的关联原片", 404)
			return
		}
		for _, item := range result.Items {
			if item.Supported {
				seen.Store(item.ID, item)
			}
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(result)
	})
	mux.HandleFunc("GET /thumb/{id}", func(w http.ResponseWriter, r *http.Request) {
		body, err := client.Thumbnail(r.Context(), r.PathValue("id"))
		if err != nil {
			http.Error(w, "thumbnail unavailable", 502)
			return
		}
		defer body.Close()
		reader := bufio.NewReader(body)
		head, _ := reader.Peek(512)
		mime := http.DetectContentType(head)
		if !strings.HasPrefix(mime, "image/") {
			http.Error(w, "invalid thumbnail", 502)
			return
		}
		w.Header().Set("Content-Type", mime)
		io.Copy(w, reader)
	})
	mux.HandleFunc("GET /preview/{id}", func(w http.ResponseWriter, r *http.Request) {
		id := strings.TrimSuffix(strings.TrimSuffix(r.PathValue("id"), ".mov"), ".mp4")
		kind, ok := seen.Load(id)
		if !ok {
			http.NotFound(w, r)
			return
		}
		if err := client.Preview(r.Context(), id, kind.(selection.Item).Type == "VIDEO", r.Header.Get("Range"), w); err != nil {
			http.Error(w, "preview unavailable", http.StatusBadGateway)
		}
	})
	var pending []string
	var prepared, preparedTarget string
	stage := func(w http.ResponseWriter, r *http.Request) {
		target := app
		if value := r.Header.Get("X-Unimich-Target"); value != "" {
			if value != "affinity" && value != "resolve" && !(value == "lightroom" && (runtime.GOOS == "darwin" || runtime.GOOS == "windows")) {
				http.Error(w, "invalid target", 400)
				return
			}
			target = value
		}

		if !active.TryLock() {
			http.Error(w, "正在处理上一批素材", 409)
			return
		}
		defer active.Unlock()
		var ids []string
		preferRAW := target == "lightroom" && r.Header.Get("X-Unimich-Prefer-RAW") == "1"
		if r.URL.Path == "/send-album" || r.URL.Path == "/album-plan" {
			var input struct{ Album, Type, Digest string }
			if (target != "resolve" && target != "lightroom") || runtime.GOOS != "darwin" || json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024)).Decode(&input) != nil {
				http.Error(w, "请选择相簿", 400)
				return
			}
			if target == "lightroom" {
				input.Type = "IMAGE"
			}
			items, err := client.AlbumItems(r.Context(), input.Album, input.Type)
			if err != nil {
				http.Error(w, err.Error(), 409)
				return
			}
			var rawCount int
			ids, rawCount, err = client.DeliveryIDs(r.Context(), items, preferRAW)
			if err != nil {
				http.Error(w, err.Error(), 502)
				return
			}
			digest := albumDigest(target, input.Album, input.Type, ids)
			if r.URL.Path == "/album-plan" {
				json.NewEncoder(w).Encode(struct {
					Count, RawCount int
					Digest          string
				}{len(ids), rawCount, digest})
				return
			}
			if input.Digest != digest {
				http.Error(w, "相簿已变化，请重新核对后导入", 409)
				return
			}
			// 每次整簿导入独立生成当次快照，不能复用手选拖放的旧路径。
			prepared = ""
		} else {
			if json.NewDecoder(http.MaxBytesReader(w, r.Body, 65536)).Decode(&ids) != nil || len(ids) == 0 || len(ids) > 500 {
				http.Error(w, "每次请选择 1 至 500 项", 400)
				return
			}
			items := make([]selection.Item, 0, len(ids))
			for _, id := range ids {
				value, ok := seen.Load(id)
				if !ok || (target != "resolve" && value.(selection.Item).Type != "IMAGE") {
					http.Error(w, "请重新检索素材", 400)
					return
				}
				items = append(items, value.(selection.Item))
			}
			if preferRAW {
				var err error
				ids, _, err = client.DeliveryIDs(r.Context(), items, true)
				if err != nil {
					http.Error(w, err.Error(), 502)
					return
				}
			}
		}
		if runtime.GOOS == "windows" && r.URL.Path != "/prepare" {
			http.Error(w, "Use Windows drag and drop", 400)
			return
		}
		if target == "lightroom" || (runtime.GOOS == "windows" && target == "resolve") {
			mount, err := resolveRoot()
			if err != nil {
				http.Error(w, err.Error(), 503)
				return
			}
			paths, err := client.NetworkFiles(ids, mount)
			if err != nil {
				http.Error(w, err.Error(), 502)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(paths)
			return
		}
		dir := prepared
		if dir == "" || preparedTarget != target || !slices.Equal(ids, pending) {
			now := time.Now()
			day := filepath.Join(root, now.Format("2006-01-02"))
			if err := os.MkdirAll(day, 0700); err != nil {
				http.Error(w, "无法创建归档目录", 500)
				return
			}
			dir = filepath.Join(day, now.Format("150405")+"-"+rand.Text()[:8])
			if target == "resolve" {
				mount, err := resolveRoot()
				if err != nil {
					http.Error(w, err.Error(), 503)
					return
				}
				if err = client.Link(dir, ids, mount); err != nil {
					http.Error(w, err.Error(), 502)
					return
				}
			} else if err := client.Stage(dir, ids); err != nil {
				http.Error(w, "下载或校验失败，请检查原片权限和可用空间", 502)
				return
			}
		}
		batch, err := selection.Read(dir)
		if err != nil {
			pending = nil
			prepared = ""
			http.Error(w, "本地素材已移动，请重新准备", 409)
			return
		}
		if r.URL.Path == "/prepare" {
			if target == "resolve" {
				if err := os.MkdirAll(filepath.Join(dir, "Exports"), 0700); err != nil {
					http.Error(w, "无法创建成片目录", 500)
					return
				}
			}
			prepared, pending, preparedTarget = dir, ids, target
			w.Header().Set("Content-Type", "application/json")
			if target == "affinity" {
				batch.Files, err = batch.EditingCopies()
				if err != nil {
					http.Error(w, "创建编辑副本失败", 500)
					return
				}
			}
			json.NewEncoder(w).Encode(batch.Files)
			return
		}
		if err := send(dir, target); err != nil {
			http.Error(w, "应用启动失败，批次目录为 "+dir, 500)
			return
		}
		pending = nil
		prepared = ""
		if r.URL.Path == "/send-album" {
			json.NewEncoder(w).Encode(map[string]any{"Count": len(ids), "Directory": dir})
			return
		}
		fmt.Fprint(w, dir)
	}
	mux.HandleFunc("GET /version/{source}/{version}", func(w http.ResponseWriter, r *http.Request) {
		committed, err := client.VersionCommitted(r.Context(), r.PathValue("source"), r.PathValue("version"))
		if err != nil {
			http.Error(w, "无法核对原图版本", 502)
			return
		}
		fmt.Fprint(w, committed)
	})
	if runtime.GOOS == "darwin" {
		mux.HandleFunc("POST /annual/{edit}", func(w http.ResponseWriter, r *http.Request) {
			if !active.TryLock() {
				http.Error(w, "正在处理上一批素材", 409)
				return
			}
			defer active.Unlock()
			var input struct{ Approval, Confirm string }
			home, err := os.UserHomeDir()
			if err != nil || json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024)).Decode(&input) != nil {
				http.Error(w, "无效审片请求", 400)
				return
			}
			receipt, err := client.PickerLightroom(r.Context(), filepath.Join(home, "Unimich Media", "Lightroom", "annual"), r.PathValue("edit"), input.Approval, input.Confirm)
			if err != nil {
				http.Error(w, "年度回传 · "+err.Error(), 502)
				return
			}
			json.NewEncoder(w).Encode(receipt)
		})
	}
	mux.HandleFunc("POST /draft/{source}/{filename}", func(w http.ResponseWriter, r *http.Request) {
		if !active.TryLock() {
			http.Error(w, "正在处理上一批素材", 409)
			return
		}
		defer active.Unlock()
		id, err := client.DraftVersion(r.Context(), r.PathValue("source"), r.PathValue("filename"), r.Body, r.Header.Get("X-Unimich-Editor") == "lightroom")
		if err != nil {
			http.Error(w, "未确认版本草稿，请检查原片归属和工作台。", 502)
			return
		}
		fmt.Fprint(w, id)
	})
	mux.HandleFunc("POST /prepare", stage)
	mux.HandleFunc("POST /send", stage)
	mux.HandleFunc("POST /album-plan", stage)
	mux.HandleFunc("POST /send-album", stage)
	routes := http.StripPrefix(prefix[:len(prefix)-1], mux)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; frame-ancestors 'none'; base-uri 'none'; object-src 'none'; form-action 'none'")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		if r.Host != host || (r.Method == "POST" && r.Header.Get("Origin") != "http://"+host) || !strings.HasPrefix(r.URL.Path, prefix) {
			http.NotFound(w, r)
			return
		}
		routes.ServeHTTP(w, r)
	})
}

// 只在本机传递摘要，确认后重新读取相簿，成员或顺序变化时拒绝交接。
func albumDigest(target, album, kind string, ids []string) string {
	data, _ := json.Marshal([]any{target, album, kind, ids})
	return fmt.Sprintf("%x", sha256.Sum256(data))
}
