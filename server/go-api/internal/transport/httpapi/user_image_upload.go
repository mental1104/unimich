package httpapi

import (
	"errors"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"io"
	"net/http"
	"strings"
)

// createUserProfileImage 流式接收原单文件 field=file，保留文件名前置覆盖与 multipart 错误顺序；业务完成后才返回头像引用。
func (s *Server) createUserProfileImage(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	reader, e := r.MultipartReader()
	if e != nil {
		if strings.HasPrefix(strings.ToLower(r.Header.Get("Content-Type")), "multipart/") {
			return &domain.Fault{Kind: domain.Invalid, Message: "Multipart: Boundary not found"}
		}
		return &domain.Fault{Kind: domain.Internal, Message: "Failed to create profile image"}
	}
	var input *domain.StagedMedia
	handedOff := false
	defer func() {
		if input != nil && !handedOff {
			_ = s.userImages.DiscardInput(*input)
		}
	}()
	override := ""
	for {
		part, e := reader.NextPart()
		if errors.Is(e, io.EOF) {
			break
		}
		if e != nil {
			return &domain.Fault{Kind: domain.Invalid, Message: "Unexpected end of form"}
		}
		if part.FileName() == "" {
			bytes, e := io.ReadAll(io.LimitReader(part, 1024*1024+1))
			_ = part.Close()
			if e != nil {
				return faceError(e, "Failed to create profile image")
			}
			if len(bytes) > 1024*1024 {
				return &domain.Fault{Kind: domain.Invalid, Message: "Field value too long - " + part.FormName()}
			}
			if part.FormName() == "filename" {
				override = string(bytes)
			}
			continue
		}
		if part.FormName() != "file" || input != nil {
			return &domain.Fault{Kind: domain.Invalid, Message: "Unexpected file field - " + part.FormName()}
		}
		name := part.FileName()
		if override != "" {
			name = override
		}
		file, e := s.userImages.Stage(r.Context(), actor, name, part)
		_ = part.Close()
		if e != nil {
			return faceError(e, "Failed to create profile image")
		}
		input = &file
	}
	if input == nil {
		return &domain.Fault{Kind: domain.Internal, Message: "Failed to create profile image"}
	}
	// 所有权交给用例后，不能在 HTTP 错误返回时误删可能已经提交的新头像。
	handedOff = true
	user, e := s.userImages.Create(r.Context(), actor, *input)
	if e != nil {
		return faceError(e, "Failed to create profile image")
	}
	writeJSON(w, 201, struct {
		UserID    string `json:"userId"`
		Path      string `json:"profileImagePath"`
		ChangedAt string `json:"profileChangedAt"`
	}{UserID: user.ID, Path: user.ProfileImagePath, ChangedAt: dateTime(user.ProfileChangedAt)})
	return nil
}
