package main

import (
	"bufio"
	"crypto/rand"
	"embed"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/mental1104/unimich/editor-bridge/selection"
)

//go:embed picker/*
var files embed.FS

func servePicker(client selection.Client, root, app string) error {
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
	server := http.Server{Handler: picker(client, root, app, host, prefix, handoff), ReadHeaderTimeout: 5 * time.Second, IdleTimeout: time.Minute}
	if err = exec.Command("open", "http://"+host+prefix).Run(); err != nil {
		return err
	}
	fmt.Println("Picker active on this Mac. Press Ctrl+C to stop.")
	return server.Serve(listener)
}

func picker(client selection.Client, root, app, host, prefix string, send func(string, string) error) http.Handler {
	mux := http.NewServeMux()
	var active sync.Mutex
	var seen sync.Map
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		data, _ := files.ReadFile("picker/index.html")
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write(data)
	})
	mux.Handle("GET /picker/", http.FileServerFS(files))
	mux.HandleFunc("GET /target", func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, app) })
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
		if app == "affinity" {
			filter.Type = "IMAGE"
		}
		results, err := client.Search(r.Context(), filter)
		if err != nil {
			http.Error(w, "检索失败，请检查网络、搜索服务和 asset.read 权限", 502)
			return
		}
		for _, item := range results.Items {
			if item.Supported && (app == "resolve" || item.Type == "IMAGE") {
				seen.Store(item.ID, true)
			}
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(results)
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
	mux.HandleFunc("POST /send", func(w http.ResponseWriter, r *http.Request) {
		if !active.TryLock() {
			http.Error(w, "已有交接任务正在下载", 409)
			return
		}
		defer active.Unlock()
		var ids []string
		if json.NewDecoder(http.MaxBytesReader(w, r.Body, 65536)).Decode(&ids) != nil || len(ids) == 0 || len(ids) > 500 {
			http.Error(w, "每次请选择 1 至 500 项", 400)
			return
		}
		for _, id := range ids {
			if _, ok := seen.Load(id); !ok {
				http.Error(w, "请重新检索素材", 400)
				return
			}
		}
		dir := filepath.Join(root, time.Now().Format("20060102-150405")+"-"+rand.Text()[:8])
		if err := client.Stage(dir, ids); err != nil {
			http.Error(w, "下载或校验失败，请检查原片权限和可用空间", 502)
			return
		}
		if err := send(dir, app); err != nil {
			http.Error(w, "应用启动失败，素材已保存在 "+dir, 500)
			return
		}
		fmt.Fprint(w, dir)
	})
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
