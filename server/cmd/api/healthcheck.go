package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"time"
)

// healthCheck 只向本容器回环地址发送 ping，不初始化服务、连接数据库或运行任何迁移。
// ctx 控制三秒以内的健康探针；address 为测试注入或由原 IMMICH_PORT 构造的本地 URL。
func healthCheck(ctx context.Context, address string) error {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address+"/api/server/ping", nil)
	if err != nil {
		return errors.New("invalid health endpoint")
	}
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	response, err := client.Do(req)
	if err != nil {
		return errors.New("health endpoint unavailable")
	}
	defer response.Body.Close()
	var body struct {
		Res string `json:"res"`
	}
	if response.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(response.Body, 1024)).Decode(&body) != nil || body.Res != "pong" {
		return errors.New("health endpoint not ready")
	}
	return nil
}

// localHealthAddress 保留原 HTTP 端口配置；探针只连接回环，不继承公开监听地址或外部 URL。
func localHealthAddress() string {
	port := os.Getenv("IMMICH_PORT")
	if port == "" {
		port = "2283"
	}
	return "http://127.0.0.1:" + port
}
