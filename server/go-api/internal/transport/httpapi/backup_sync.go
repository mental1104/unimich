package httpapi

import (
	"bytes"
	"encoding/json"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"io"
	"net/http"
)

// backupSyncLease 仅接受有界JSON命令；租约冲突返回held=false，网络/鉴权失败不允许客户端绕过。
func (s *Server) backupSyncLease(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	w.Header().Set("Cache-Control", "private, no-store")
	var body struct {
		Token  string `json:"token"`
		Action string `json:"action"`
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, 1025))
	if err != nil || len(raw) > 1024 {
		return invalidBody()
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&body) != nil {
		return invalidBody()
	}
	var extra any
	if decoder.Decode(&extra) != io.EOF {
		return invalidBody()
	}
	held, err := s.backupSync.Command(r.Context(), actor, body.Token, body.Action)
	if err != nil {
		return err
	}
	writeJSON(w, 200, map[string]any{"held": held && body.Action != "release", "ttlSeconds": 180})
	return nil
}
