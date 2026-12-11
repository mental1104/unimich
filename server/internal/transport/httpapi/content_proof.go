package httpapi

import (
	"encoding/json"
	"github.com/go-chi/chi/v5"
	"github.com/mental1104/immich/server/internal/application"
	"github.com/mental1104/immich/server/internal/domain"
	"net/http"
	"strings"
	"time"
)

// UseContentProofs 在开始接收请求前装配可选免传服务；旧 API 不改变路径、鉴权或上传回执。
func (s *Server) UseContentProofs(proofs *application.ContentProofs) { s.contentProofs = proofs }

// contentProofRoutes 只在独立 fork 命名空间注册鉴权接口，不注册公开哈希存在查询。
func (s *Server) contentProofRoutes(r chi.Router) {
	s.route(r, "GET", "/api/fork/content/capabilities", "asset.upload", false, s.contentCapabilities)
	s.route(r, "POST", "/api/fork/content/challenges", "asset.upload", false, s.contentChallenge)
	s.route(r, "POST", "/api/fork/content/challenges/{id}/complete", "asset.upload", false, s.contentComplete)
	s.route(r, "POST", "/api/fork/content/challenges/{id}/verify", "asset.upload", false, s.contentComplete)
	s.route(r, "GET", "/api/fork/content/challenges/{id}/verify", "asset.upload", false, s.contentVerification)
}

// contentCapabilities 只报告协议是否启用，actor 不能借分享链接查询；不包含任何文件存在性。
func (s *Server) contentCapabilities(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	if actor.SharedLink != nil {
		return &domain.Fault{Kind: domain.Unauthenticated, Message: "Login required"}
	}
	enabled := s.contentProofs != nil
	if enabled {
		var err error
		enabled, err = s.contentProofs.Enabled(r.Context())
		if err != nil {
			return err
		}
	}
	photos, videos := false, false
	if s.contentProofs != nil {
		var err error
		photos, err = s.contentProofs.MediaEnabled(r.Context(), "IMAGE")
		if err != nil {
			return err
		}
		videos, err = s.contentProofs.MediaEnabled(r.Context(), "VIDEO")
		if err != nil {
			return err
		}
	}
	writeJSON(w, 200, struct {
		Photos         bool  `json:"photos"`
		Videos         bool  `json:"videos"`
		Enabled        bool  `json:"enabled"`
		Protocol       int   `json:"protocol"`
		MaxBytes       int64 `json:"maxBytes"`
		MaxFileBytes   int64 `json:"maxFileBytes"`
		ProofProtocols []int `json:"proofProtocols"`
	}{photos, videos, enabled, 1, application.ContentProofMaxBytes, application.ContentProofMaxFileBytes, []int{1, 2}})
	return nil
}

// contentChallenge 签发与账号、文件名、大小和完整 SHA-256 绑定的新鲜随机挑战；不查内容目录。
func (s *Server) contentChallenge(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	if s.contentProofs == nil {
		return &domain.Fault{Kind: domain.Unavailable, Message: "Content verification unavailable"}
	}
	if enabled, err := s.contentProofs.Enabled(r.Context()); err != nil {
		return err
	} else if !enabled {
		return &domain.Fault{Kind: domain.Unavailable, Message: "Content verification is awaiting inventory"}
	}
	var input struct {
		SHA256   string `json:"sha256"`
		Size     int64  `json:"size"`
		Filename string `json:"filename"`
		Protocol int    `json:"protocol"`
	}
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 16*1024)).Decode(&input) != nil {
		return invalidBody()
	}
	if input.Protocol != 0 && input.Protocol != 1 && input.Protocol != 2 {
		return invalidBody()
	}
	challenge, err := s.contentProofs.Issue(r.Context(), actor, input.SHA256, input.Size, input.Filename, input.Protocol == 2)
	if err != nil {
		return err
	}
	writeJSON(w, 201, challenge)
	return nil
}

// contentComplete 完整持有证明通过后才同步创建本人的资产；所有不能验证的情况统一请求普通上传。
func (s *Server) contentComplete(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	if s.contentProofs == nil {
		return &domain.Fault{Kind: domain.Unavailable, Message: "Content verification unavailable"}
	}
	var input struct {
		Proof      string  `json:"proof"`
		Created    string  `json:"fileCreatedAt"`
		Modified   string  `json:"fileModifiedAt"`
		Favorite   bool    `json:"isFavorite"`
		Hidden     bool    `json:"hidden"`
		Visibility string  `json:"visibility"`
		MotionID   *string `json:"livePhotoVideoId"`
	}
	id := chi.URLParam(r, "id")
	if !validID(id) || json.NewDecoder(http.MaxBytesReader(w, r.Body, 16*1024)).Decode(&input) != nil {
		return invalidBody()
	}
	created, err := time.Parse(time.RFC3339Nano, input.Created)
	if err != nil {
		return invalidBody()
	}
	modified, err := time.Parse(time.RFC3339Nano, input.Modified)
	if err != nil {
		return invalidBody()
	}
	if input.MotionID != nil && !validID(*input.MotionID) {
		return invalidBody()
	}
	if strings.HasSuffix(r.URL.Path, "/verify") {
		progress, err := s.contentProofs.StartVerification(r.Context(), actor, id, input.Proof, created, modified, input.Favorite, input.Hidden, input.MotionID, input.Visibility)
		if err != nil {
			return err
		}
		status := 200
		if progress.Status == "processing" {
			status = 202
		}
		writeJSON(w, status, progress)
		return nil
	}
	result, err := s.contentProofs.Complete(r.Context(), actor, id, input.Proof, created, modified, input.Favorite, input.Hidden, input.MotionID)
	if err != nil {
		return err
	}
	if result == nil {
		writeJSON(w, 200, struct {
			Status string `json:"status"`
		}{"upload-required"})
		return nil
	}
	status := 201
	if result.Status == "duplicate" {
		status = 200
	}
	writeJSON(w, status, result)
	return nil
}

func (s *Server) contentVerification(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	if s.contentProofs == nil {
		return &domain.Fault{Kind: domain.Unavailable, Message: "Content verification unavailable"}
	}
	progress, err := s.contentProofs.Verification(actor, r.PathValue("id"))
	if err != nil {
		return err
	}
	status := 200
	if progress.Status == "processing" {
		status = 202
	}
	writeJSON(w, status, progress)
	return nil
}
