package httpapi

import (
	"bytes"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"github.com/mental1104/immich/server/internal/domain"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"time"
)

// mediaMetadataBody 区分缺失 key/value；value 必须为对象，保留对象内的 JSON 值。
type mediaMetadataBody struct {
	Key   *string                    `json:"key"`
	Value map[string]json.RawMessage `json:"value"`
}

// uploadMedia 接收 actor 的真实 multipart r，流式写入新文件；持久引用后不再按失败暂存回收，w 返回创建或判重。
func (s *Server) uploadMedia(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	claimed := r.Header.Values("X-Unimich-SHA256")
	if checksum := r.Header.Get("x-immich-checksum"); checksum != "" && len(claimed) == 0 {
		if actor.SharedLink != nil && !actor.SharedLink.AllowUpload {
			return &domain.Fault{Kind: domain.Invalid, Message: "Not found or no asset.upload access"}
		}
		var hash []byte
		if len(checksum) == 28 {
			hash, _ = base64.StdEncoding.DecodeString(checksum)
		} else {
			hash, _ = hex.DecodeString(checksum)
		}
		duplicate, e := s.media.Duplicate(r.Context(), actor, hash)
		if e != nil {
			return e
		}
		if duplicate != nil {
			writeJSON(w, 200, duplicate)
			return nil
		}
	}
	// 与原上传拦截器一致：已知内容优先返回重复，其余请求在解析multipart以前检查准备门禁。
	if err := s.media.CheckUploadAccess(r.Context(), actor, ""); err != nil {
		return err
	}
	reader, e := r.MultipartReader()
	if e != nil {
		// 原DTO在文件检查前验证日期；JSON请求也必须保留相同缺失/类型明细。
		var fields map[string]json.RawMessage
		if e := decode(r, &fields); e != nil {
			return e
		}
		if e := requiredInput(fields, inputRequirement{Name: "fileCreatedAt", Type: "string", Label: "ISO 8601 datetime string"}, inputRequirement{Name: "fileModifiedAt", Type: "string", Label: "ISO 8601 datetime string"}); e != nil {
			return e
		}
		return invalidBody()
	}
	fields := map[string]string{}
	files := []domain.StagedMedia{}
	var asset, sidecar *domain.StagedMedia
	retained := false
	// 解析或校验失败只撤销本请求新文件；持久资产和其他用户文件从不进入此列表。
	defer func() {
		if !retained {
			for _, file := range files {
				_ = s.media.Discard(file)
			}
		}
	}()
	for {
		part, e := reader.NextPart()
		if errors.Is(e, io.EOF) {
			break
		}
		if e != nil {
			return invalidBody()
		}
		name := part.FormName()
		if part.FileName() == "" {
			bytes, e := io.ReadAll(io.LimitReader(part, 1024*1024+1))
			if e != nil {
				return e
			}
			if len(bytes) > 1024*1024 {
				return invalidBody()
			}
			if _, exists := fields[name]; exists {
				return invalidBody()
			}
			fields[name] = string(bytes)
			continue
		}
		if name != "assetData" && name != "sidecarData" {
			return invalidBody()
		}
		if (name == "assetData" && asset != nil) || (name == "sidecarData" && sidecar != nil) {
			return invalidBody()
		}
		if actor.SharedLink != nil && !actor.SharedLink.AllowUpload {
			return &domain.Fault{Kind: domain.Unauthenticated, Message: "Unauthorized"}
		}
		filename := part.FileName()
		if fields["filename"] != "" {
			filename = fields["filename"]
		}
		file, e := s.media.Stage(r.Context(), actor, filename, name == "sidecarData", part)
		if e != nil {
			return e
		}
		files = append(files, file)
		if name == "assetData" {
			asset = &file
		} else {
			sidecar = &file
		}
	}
	// 保留缺失与显式空字符串的差别；暂存文件在任何校验失败时由上方defer精确回收。
	dateFields := map[string]json.RawMessage{}
	for key, value := range fields {
		dateFields[key], _ = json.Marshal(value)
	}
	if e := requiredInput(dateFields, inputRequirement{Name: "fileCreatedAt", Type: "string", Label: "ISO 8601 datetime string"}, inputRequirement{Name: "fileModifiedAt", Type: "string", Label: "ISO 8601 datetime string"}); e != nil {
		return e
	}
	if asset == nil {
		return invalidBody()
	}
	if len(claimed) > 0 {
		digest, err := hex.DecodeString(claimed[0])
		if len(claimed) != 1 || err != nil || len(digest) != 32 || asset.Evidence == nil || !bytes.Equal(digest, asset.Evidence.FileSHA256) {
			return invalidBody()
		}
	}
	created, e := time.Parse(time.RFC3339Nano, fields["fileCreatedAt"])
	if e != nil {
		return invalidBody()
	}
	modified, e := time.Parse(time.RFC3339Nano, fields["fileModifiedAt"])
	if e != nil {
		return invalidBody()
	}
	input := domain.MediaCreate{File: *asset, Sidecar: sidecar, CreatedAt: created, ModifiedAt: modified, Visibility: "timeline"}
	if filename, exists := fields["filename"]; exists {
		input.File.Name = filename
	}
	if favorite, exists := fields["isFavorite"]; exists {
		if favorite != "true" && favorite != "false" {
			return invalidBody()
		}
		input.Favorite = favorite == "true"
	}
	if visibility, exists := fields["visibility"]; exists {
		switch visibility {
		case "timeline", "archive", "hidden", "locked":
			input.Visibility = visibility
		default:
			return invalidBody()
		}
	}
	if value, exists := fields["duration"]; exists {
		duration := int64(0)
		if value != "" {
			var e error
			duration, e = strconv.ParseInt(value, 10, 32)
			if e != nil || duration < 0 {
				return invalidBody()
			}
		}
		if duration != 0 {
			v := int32(duration)
			input.Duration = &v
		}
	}
	if _, exists := fields["livePhotoVideoId"]; exists {
		id, issues := activityUUID(dateFields["livePhotoVideoId"], "livePhotoVideoId", false)
		if err := hlsValidation(issues); err != nil {
			return err
		}
		input.MotionID = id
	}
	if metadata, exists := fields["metadata"]; exists {
		var values []mediaMetadataBody
		if e := json.Unmarshal([]byte(metadata), &values); e != nil || values == nil {
			return invalidBody()
		}
		for _, item := range values {
			if item.Key == nil || item.Value == nil {
				return invalidBody()
			}
			value, e := json.Marshal(item.Value)
			if e != nil {
				return e
			}
			input.Metadata = append(input.Metadata, domain.Metadata{Key: *item.Key, Value: value})
		}
	}
	input.File.Multipart = true
	result, persisted, e := s.media.Upload(r.Context(), actor, input)
	retained = persisted
	if e != nil {
		return e
	}
	status := 201
	if result.Status == "duplicate" {
		slog.Info("upload_deduplicated", "kind", "owner", "files", 1, "bytes", asset.Size)
		status = 200
	}
	writeJSON(w, status, result)
	return nil
}
