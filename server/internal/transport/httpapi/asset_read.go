package httpapi

import (
	"encoding/base64"
	"fmt"
	"github.com/go-chi/chi/v5"
	"github.com/mental1104/immich/server/internal/application"
	"github.com/mental1104/immich/server/internal/capture"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/whitebalance"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// exifResponse 显式保留原 EXIF 响应的 null 和数据库 JSON 日期文本，不暴露内部列。
type exifResponse struct {
	Capture   *capture.Result        `json:"capture,omitempty"`
	Histogram *domain.AssetHistogram `json:"histogram,omitempty"`

	WhiteBalance   *whitebalance.Info `json:"whiteBalance,omitempty"`
	Make           *string            `json:"make"`
	Model          *string            `json:"model"`
	Width          *int32             `json:"exifImageWidth"`
	Height         *int32             `json:"exifImageHeight"`
	Size           *int64             `json:"fileSizeInByte"`
	Orientation    *string            `json:"orientation"`
	OriginalAt     *string            `json:"dateTimeOriginal"`
	ModifiedAt     *string            `json:"modifyDate"`
	TimeZone       *string            `json:"timeZone"`
	LensModel      *string            `json:"lensModel"`
	FNumber        *float64           `json:"fNumber"`
	FocalLength    *float64           `json:"focalLength"`
	ISO            *int32             `json:"iso"`
	ExposureTime   *string            `json:"exposureTime"`
	Latitude       *float64           `json:"latitude"`
	Longitude      *float64           `json:"longitude"`
	City           *string            `json:"city"`
	State          *string            `json:"state"`
	Country        *string            `json:"country"`
	Description    string             `json:"description"`
	ProjectionType *string            `json:"projectionType"`
	Rating         *int32             `json:"rating"`
}

// assetPersonResponse 是详情中的浏览者命名人物；原详情不加载人物共享关系，因此这些列表按原映射为空。
type assetPersonResponse struct {
	ID          string         `json:"id"`
	Name        string         `json:"name"`
	BirthDate   *string        `json:"birthDate"`
	Thumbnail   string         `json:"thumbnailPath"`
	Hidden      bool           `json:"isHidden"`
	Favorite    bool           `json:"isFavorite"`
	Color       *string        `json:"color,omitempty"`
	UpdatedAt   string         `json:"updatedAt"`
	OtherPeople []string       `json:"otherPeople"`
	SharedBy    []userResponse `json:"sharedBy"`
	SharedWith  []userResponse `json:"sharedWith"`
}

// assetStackResponse 保存原详情的可见子资产计数。
type assetStackResponse struct {
	ID        string `json:"id"`
	PrimaryID string `json:"primaryAssetId"`
	Count     int64  `json:"assetCount"`
}

// assetTaskResponse 不包含数据库内部时间，阶段时间允许显式 null。
type assetTaskResponse struct {
	Name        string  `json:"taskName"`
	Status      string  `json:"status"`
	Attempts    int32   `json:"attempts"`
	Generation  int32   `json:"generation"`
	QueuedAt    *string `json:"queuedAt"`
	StartedAt   *string `json:"startedAt"`
	CompletedAt *string `json:"completedAt"`
	FailedAt    *string `json:"failedAt"`
	Error       *string `json:"errorMessage"`
}

// assetResponse 将持久资产映射为兼容 DTO；不存在的 EXIF 省略，真实空关联保留列表。
type assetResponse struct {
	ID               string                `json:"id"`
	CreatedAt        string                `json:"createdAt"`
	OwnerID          string                `json:"ownerId"`
	Owner            userResponse          `json:"owner"`
	LibraryID        *string               `json:"libraryId"`
	Type             string                `json:"type"`
	OriginalPath     string                `json:"originalPath"`
	OriginalName     string                `json:"originalFileName"`
	MIME             string                `json:"originalMimeType"`
	Thumbhash        *string               `json:"thumbhash"`
	FileCreatedAt    string                `json:"fileCreatedAt"`
	FileModifiedAt   string                `json:"fileModifiedAt"`
	LocalDateTime    string                `json:"localDateTime"`
	UpdatedAt        string                `json:"updatedAt"`
	Favorite         bool                  `json:"isFavorite"`
	Archived         bool                  `json:"isArchived"`
	Trashed          bool                  `json:"isTrashed"`
	Visibility       string                `json:"visibility"`
	Duration         *int32                `json:"duration"`
	EXIF             *exifResponse         `json:"exifInfo,omitempty"`
	LivePhotoVideoID *string               `json:"livePhotoVideoId"`
	Tags             []albumTagResponse    `json:"tags"`
	People           []assetPersonResponse `json:"people"`
	Checksum         string                `json:"checksum"`
	Stack            *assetStackResponse   `json:"stack"`
	Offline          bool                  `json:"isOffline"`
	HasMetadata      bool                  `json:"hasMetadata"`
	DuplicateID      *string               `json:"duplicateId"`
	Resized          bool                  `json:"resized"`
	Width            *int32                `json:"width"`
	Height           *int32                `json:"height"`
	Edited           bool                  `json:"isEdited"`
	Tasks            *[]assetTaskResponse  `json:"taskStatuses,omitempty"`
}

// nullableDate 将 value 映射为原 JavaScript Date 的毫秒 UTC 字符串；nil 保留 null。
func nullableDate(value *time.Time) *string {
	if value == nil {
		return nil
	}
	s := dateTime(*value)
	return &s
}

// assetDTO 把 row 映射为 actor 可见的详情，收藏仅在 actor 为 owner 时为真。
func assetDTO(row domain.AssetDetail, actor domain.Actor) assetResponse {
	result := assetResponse{ID: row.ID, CreatedAt: dateTime(row.CreatedAt), OwnerID: row.OwnerID, Owner: userDTO(row.Owner), LibraryID: row.LibraryID, Type: row.Type, OriginalPath: row.OriginalPath, OriginalName: row.OriginalName, MIME: domain.MediaMIME(row.OriginalName), FileCreatedAt: dateTime(row.FileCreatedAt), FileModifiedAt: dateTime(row.FileModifiedAt), LocalDateTime: dateTime(row.LocalDateTime), UpdatedAt: dateTime(row.UpdatedAt), Favorite: row.Favorite && row.OwnerID == actor.User.ID, Archived: row.Visibility == "archive", Trashed: row.DeletedAt != nil, Visibility: row.Visibility, Duration: row.Duration, LivePhotoVideoID: row.LivePhotoVideoID, Tags: []albumTagResponse{}, People: []assetPersonResponse{}, Checksum: base64.StdEncoding.EncodeToString(row.Hash), Offline: row.Offline, HasMetadata: true, DuplicateID: row.DuplicateID, Resized: true, Width: row.Width, Height: row.Height, Edited: row.Edited}
	if len(row.Thumbhash) > 0 {
		value := base64.StdEncoding.EncodeToString(row.Thumbhash)
		result.Thumbhash = &value
	}
	if e := row.EXIF; e != nil {
		result.EXIF = &exifResponse{WhiteBalance: e.WhiteBalance, Make: e.Make, Model: e.Model, Width: e.Width, Height: e.Height, Size: e.Size, Orientation: e.Orientation, OriginalAt: e.OriginalAt, ModifiedAt: e.ModifiedAt, TimeZone: e.TimeZone, LensModel: e.LensModel, FNumber: e.FNumber, FocalLength: e.FocalLength, ISO: e.ISO, ExposureTime: e.ExposureTime, Latitude: e.Latitude, Longitude: e.Longitude, City: e.City, State: e.State, Country: e.Country, Description: e.Description, ProjectionType: e.ProjectionType, Rating: e.Rating}
		if e.Size != nil && *e.Size == 0 {
			result.EXIF.Size = nil
		}
	}
	for _, t := range row.Tags {
		parts := strings.Split(t.Value, "/")
		created, updated := dateTime(t.CreatedAt), dateTime(t.UpdatedAt)
		if t.CreatedText != "" {
			created = t.CreatedText
		}
		if t.UpdatedText != "" {
			updated = t.UpdatedText
		}
		result.Tags = append(result.Tags, albumTagResponse{ID: t.ID, ParentID: t.ParentID, Name: parts[len(parts)-1], Value: t.Value, CreatedAt: created, UpdatedAt: updated, Color: t.Color})
	}
	for _, p := range row.People {
		person := assetPersonResponse{ID: p.ID, Name: p.Name, Thumbnail: p.Thumbnail, Hidden: p.Hidden, Favorite: p.Favorite, Color: p.Color, UpdatedAt: dateTime(p.UpdatedAt), OtherPeople: []string{}, SharedBy: []userResponse{}, SharedWith: []userResponse{}}
		if p.BirthDate != nil {
			value := p.BirthDate.Format("2006-01-02")
			person.BirthDate = &value
		}
		result.People = append(result.People, person)
	}
	if row.Stack != nil {
		result.Stack = &assetStackResponse{ID: row.Stack.ID, PrimaryID: row.Stack.PrimaryID, Count: row.Stack.Count}
	}
	if row.Tasks != nil {
		tasks := make([]assetTaskResponse, 0, len(row.Tasks))
		for _, t := range row.Tasks {
			tasks = append(tasks, assetTaskResponse{Name: t.Name, Status: t.Status, Attempts: t.Attempts, Generation: t.Generation, QueuedAt: nullableDate(t.QueuedAt), StartedAt: nullableDate(t.StartedAt), CompletedAt: nullableDate(t.CompletedAt), FailedAt: nullableDate(t.FailedAt), Error: t.Error})
		}
		result.Tasks = &tasks
	}
	return result
}

// assetReadRoutes 在 router 注册详情和实际文件读取，HEAD 沿用同一鉴权与定位逻辑。
func (s *Server) assetReadRoutes(router chi.Router) {
	s.route(router, "GET", "/api/assets/{id}", "asset.read", false, s.assetDetail)
	s.route(router, "GET", "/api/fork/assets/{id}/captions", "asset.read", false, s.assetCaptions)
	for _, method := range []string{"GET", "HEAD"} {
		s.route(router, method, "/api/assets/{id}/original", "asset.download", false, s.assetOriginal)
		s.route(router, method, "/api/assets/{id}/thumbnail", "asset.view", false, s.assetThumbnail)
		s.route(router, method, "/api/assets/{id}/video/playback", "asset.view", false, s.assetVideo)
	}
}

// assetDetail 校验 r 的 id，为 actor 读取真实关系并向 w 返回协议 DTO。
func (s *Server) assetDetail(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	id := chi.URLParam(r, "id")
	if !validID(id) {
		return invalidBody()
	}
	result, e := s.assetRead.Detail(r.Context(), actor, id)
	if e != nil {
		return e
	}
	writeJSON(w, 200, assetViewDTO(result, actor))
	return nil
}

// assetOriginal 为 actor 处理 r 的原片请求，w 保留文件 Range 与缓存语义。
func (s *Server) assetOriginal(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	return s.assetFile(w, r, actor, "original")
}

// assetThumbnail 为 actor 处理 r 的缩略图请求，w 保留原片及 preview 降级重定向。
func (s *Server) assetThumbnail(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	return s.assetFile(w, r, actor, "thumbnail")
}

// assetVideo 保留原开关：启用时返回真实 HLS 主列表及 stream/ 相对链接；关闭时沿用视频文件 Range。
func (s *Server) assetVideo(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	if s.experimentalHLS {
		if e := hlsUUIDs(r, "id"); e != nil {
			return e
		}
		body, e := s.hls.MainPlayback(r.Context(), actor, chi.URLParam(r, "id"))
		if e != nil {
			return e
		}
		w.Header().Set("Cache-Control", "private, no-store")
		writeHLSPlaylist(w, r, body)
		return nil
	}
	return s.assetFile(w, r, actor, "video")
}

// encodeFilename 按原 encodeURIComponent 编码 name，保留原 filename*=UTF-8 写法。
func encodeFilename(name string) string {
	encoded := url.QueryEscape(name)
	encoded = strings.ReplaceAll(encoded, "+", "%20")
	for _, item := range [][2]string{{"%21", "!"}, {"%27", "'"}, {"%28", "("}, {"%29", ")"}, {"%2A", "*"}} {
		encoded = strings.ReplaceAll(encoded, item[0], item[1])
	}
	return encoded
}

// mediaResponseWriter 延后文件发送层错误，保持原服务将 RangeError 转成 404 的行为，不改成新的 416 契约。
type mediaResponseWriter struct {
	http.ResponseWriter
	status int
}

// WriteHeader 仅在 status 成功时立即写入网络，错误状态留给外层统一映射。
func (w *mediaResponseWriter) WriteHeader(status int) {
	if w.status != 0 {
		return
	}
	w.status = status
	if status < 400 {
		w.ResponseWriter.WriteHeader(status)
	}
}

// Write 发送 p 的成功正文；文件层错误正文丢弃，外层会写兼容错误封套。
func (w *mediaResponseWriter) Write(p []byte) (int, error) {
	if w.status == 0 {
		w.WriteHeader(200)
	}
	if w.status >= 400 {
		return len(p), nil
	}
	return w.ResponseWriter.Write(p)
}

// assetFile 处理 actor 的 r 文件请求；kind 表示原片/缩略图/视频，w 只使用已鉴权并打开的文件。
func (s *Server) assetFile(w http.ResponseWriter, r *http.Request, actor domain.Actor, kind string) error {
	id := chi.URLParam(r, "id")
	if !validID(id) {
		return invalidBody()
	}
	query := r.URL.Query()
	edited := false
	if query.Has("edited") {
		value := query.Get("edited")
		if value != "true" && value != "false" {
			return invalidBody()
		}
		edited = value == "true"
	}
	if kind == "thumbnail" {
		if value, exists := query["size"]; exists {
			if len(value) != 1 {
				return invalidBody()
			}
			switch value[0] {
			case "original":
				query.Del("size")
				mediaRedirect(w, r, "original?"+query.Encode())
				return nil
			case "fullsize", "preview", "thumbnail":
				kind = value[0]
			default:
				return invalidBody()
			}
		}
	}
	result, e := s.assetRead.File(r.Context(), actor, id, kind, edited)
	if e != nil {
		// 原原片/播放控制器把 service 放在 sendFile 内，业务拒绝和文件错误统一隐藏为默认 404；缩略图在外校验，保留原细节。
		if kind == "original" || kind == "video" {
			return &domain.Fault{Kind: domain.Missing, Message: "Not Found"}
		}
		return e
	}
	if result.Redirect != "" {
		location := r.URL.Path
		if result.Redirect == "original" {
			location = "original"
			query.Del("size")
		} else {
			query.Set("size", result.Redirect)
		}
		mediaRedirect(w, r, location+"?"+query.Encode())
		return nil
	}
	return serveMediaDownload(w, r, result)
}

// serveMediaDownload 发送已鉴权打开的 result，归一化 r 的原 Range/条件请求，所有路径均关闭文件。
func serveMediaDownload(w http.ResponseWriter, r *http.Request, result application.MediaDownload) error {
	return serveMediaWithCache(w, r, result, "private, max-age=86400, no-transform, stale-while-revalidate=2592000, stale-if-error=2592000")
}

// serveMediaWithCache 将已打开的 result 发送到 w，r 保留原 Range 语义；cache 是调用模块规定的私有缓存头。
// 所有返回路径关闭文件，发送层错误保留原 JSON 404 与文件头。
func serveMediaWithCache(w http.ResponseWriter, r *http.Request, result application.MediaDownload, cache string) error {
	defer result.Stream.Close()
	w.Header().Set("Content-Type", result.ContentType)
	w.Header().Set("Cache-Control", cache)
	etag := fmt.Sprintf("W/\"%x-%x\"", result.Stat.Size, result.Stat.ModifiedAt.UnixMilli())
	w.Header().Set("ETag", etag)
	w.Header().Set("Accept-Ranges", "bytes")
	if result.Name != "" {
		w.Header().Set("Content-Disposition", "inline; filename*=UTF-8''"+encodeFilename(result.Name))
	}
	if result.ContentType == "image/svg+xml" || result.ContentType == "image/svg" {
		w.Header().Set("Content-Type", "image/svg+xml")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'none'; style-src 'unsafe-inline'; img-src data:; font-src data:; base-uri 'none'; frame-ancestors 'none'; sandbox")
		w.Header().Set("X-Content-Type-Options", "nosniff")
	}
	response := &mediaResponseWriter{ResponseWriter: w}
	// 原 send 实现接受自身 weak ETag 的 If-Range；Go 标准库按强比较拒绝它，需要明确保留既有行为。
	fileRequest := r
	if validator := r.Header.Get("If-Range"); strings.Contains(validator, "\"") && strings.Contains(w.Header().Get("ETag"), validator) {
		fileRequest = r.Clone(r.Context())
		fileRequest.Header.Del("If-Range")
	}
	// send 会忽略语法无效或多个不相邻区间，而标准库可能返回 multipart 或 RangeError。
	if rangeHeader := r.Header.Get("Range"); rangeHeader != "" {
		normalized := compatibleMediaRange(rangeHeader, result.Stat.Size)
		if fileRequest == r {
			fileRequest = r.Clone(r.Context())
		}
		if normalized == "" {
			fileRequest.Header.Del("Range")
		} else {
			fileRequest.Header.Set("Range", normalized)
		}
	}
	http.ServeContent(response, fileRequest, result.Name, result.Stat.ModifiedAt, result.Stream)
	if response.status >= 400 {
		w.Header().Del("Content-Length")
		// Go 会清除发送层错误的缓存头；原 send 保留这些文件头，即使随后映射为 JSON 404。
		w.Header().Set("ETag", etag)
		w.Header().Set("Cache-Control", cache)
		w.Header().Set("Last-Modified", result.Stat.ModifiedAt.UTC().Format(http.TimeFormat))
		return &domain.Fault{Kind: domain.Missing, Message: "Not Found"}
	}
	return nil
}

// mediaRedirect 向 w 返回 location 的相对 Location，r 为 HEAD 时不发送正文；不能用标准 Redirect 自动改为绝对路径。
func mediaRedirect(w http.ResponseWriter, r *http.Request, location string) {
	w.Header().Set("Location", location)
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(302)
	if r.Method != "HEAD" {
		_, _ = io.WriteString(w, "Found. Redirecting to "+location)
	}
}

func (s *Server) assetCaptions(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	w.Header().Set("Cache-Control", "private, no-store")
	id, err := tagID(r)
	if err != nil {
		return err
	}
	cues, err := s.assetRead.Captions(r.Context(), actor, id)
	if err != nil {
		return err
	}
	if cues == nil {
		cues = []domain.SpeechMatch{}
	}
	writeJSON(w, 200, cues)
	return nil
}
