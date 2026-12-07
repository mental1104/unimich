package httpapi

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"github.com/go-chi/chi/v5"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"net/http"
)

// syncAckResponse 只返回原 type/ack，不暴露会话 ID 或数据库内部字段。
type syncAckResponse struct {
	Type string `json:"type"`
	Ack  string `json:"ack"`
}

// syncAssetResponse 与 AssetV2 的原同步字段一一对应，不能使用详情 DTO 替代。
type syncAssetResponse struct {
	ID               string  `json:"id"`
	OwnerID          string  `json:"ownerId"`
	OriginalName     string  `json:"originalFileName"`
	Thumbhash        *string `json:"thumbhash"`
	Checksum         string  `json:"checksum"`
	FileCreatedAt    string  `json:"fileCreatedAt"`
	FileModifiedAt   string  `json:"fileModifiedAt"`
	CreatedAt        string  `json:"createdAt"`
	LocalDateTime    string  `json:"localDateTime"`
	Duration         *int32  `json:"duration"`
	Type             string  `json:"type"`
	DeletedAt        *string `json:"deletedAt"`
	Favorite         bool    `json:"isFavorite"`
	Visibility       string  `json:"visibility"`
	LivePhotoVideoID *string `json:"livePhotoVideoId"`
	StackID          *string `json:"stackId"`
	LibraryID        *string `json:"libraryId"`
	Width            *int32  `json:"width"`
	Height           *int32  `json:"height"`
	Edited           bool    `json:"isEdited"`
}

// syncEXIFResponse 复用公开 EXIF 字段，但使用原生同步日期而非详情的 PostgreSQL JSON 文本。
type syncEXIFResponse struct {
	exifResponse
	AssetID            string   `json:"assetId"`
	ProfileDescription *string  `json:"profileDescription"`
	FPS                *float64 `json:"fps"`
}

// syncUserResponse 保留同步公开资料原始 null，不套用普通资料接口推导的默认头像色。
type syncUserResponse struct {
	ID               string  `json:"id"`
	Name             string  `json:"name"`
	Email            string  `json:"email"`
	AvatarColor      *string `json:"avatarColor"`
	DeletedAt        *string `json:"deletedAt"`
	ProfileChangedAt string  `json:"profileChangedAt"`
	HasProfileImage  bool    `json:"hasProfileImage"`
}

// syncAuthUserResponse 严格白名单输出本人同步字段，不输出 password 或数据库凭据摘要。
type syncAuthUserResponse struct {
	syncUserResponse
	Admin        bool    `json:"isAdmin"`
	PIN          *string `json:"pinCode"`
	OAuthID      *string `json:"oauthId"`
	StorageLabel *string `json:"storageLabel"`
	QuotaSize    *int64  `json:"quotaSizeInBytes"`
	QuotaUsage   int64   `json:"quotaUsageInBytes"`
}

// syncRoutes 为 router 注册实际同步及会话检查点入口，控制器权限与原声明一致。
func (s *Server) syncRoutes(router chi.Router) {
	s.route(router, "POST", "/api/sync/stream", "sync.stream", false, s.syncStream)
	s.route(router, "GET", "/api/sync/ack", "syncCheckpoint.read", false, s.syncAcks)
	s.route(router, "POST", "/api/sync/ack", "syncCheckpoint.update", false, s.setSyncAcks)
	s.route(router, "DELETE", "/api/sync/ack", "syncCheckpoint.delete", false, s.deleteSyncAcks)
}

// syncAcks 为 actor 当前会话读取真实确认，向 w 返回原 type/ack 列表，r 只提供取消上下文。
func (s *Server) syncAcks(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	rows, e := s.sync.Acks(r.Context(), actor)
	if e != nil {
		return e
	}
	result := make([]syncAckResponse, 0, len(rows))
	for _, row := range rows {
		result = append(result, syncAckResponse{Type: row.Type, Ack: row.Ack})
	}
	writeJSON(w, 200, result)
	return nil
}

// setSyncAcks 校验 r 的原字符串列表上限，为 actor 会话保存确认，w 成功时只返回 204。
func (s *Server) setSyncAcks(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	var body struct {
		Acks []string `json:"acks" required:"true"`
	}
	if e := decode(r, &body); e != nil {
		return e
	}
	if body.Acks == nil || len(body.Acks) > 1000 {
		return invalidBody()
	}
	if e := s.sync.SetAcks(r.Context(), actor, body.Acks); e != nil {
		return e
	}
	writeJSON(w, 204, nil)
	return nil
}

// deleteSyncAcks 校验 r 中可选的合法 types，只删除 actor 会话确认，w 成功时无正文。
func (s *Server) deleteSyncAcks(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	var body struct {
		Types []string `json:"types"`
	}
	if e := decode(r, &body); e != nil {
		return e
	}
	for _, kind := range body.Types {
		if !oneOf(kind, domain.SyncEntityTypes[:]...) {
			return invalidBody()
		}
	}
	if e := s.sync.DeleteAcks(r.Context(), actor, body.Types); e != nil {
		return e
	}
	writeJSON(w, 204, nil)
	return nil
}

// syncStream 验证 r 的类型后，以 actor 的会话逐条向 w 写出 JSONL，不缓冲完整媒体库，不自动确认。
// 任何写入/断连错误都会终止后续取数；发送开始后不追加普通 JSON 错误或虚假的完成帧。
func (s *Server) syncStream(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	// 原@Header在参数pipe前生效；校验失败同样禁止压缩，权限门禁仍由外层执行。
	w.Header().Set("Cache-Control", "no-transform")
	var body struct {
		Types []string `json:"types" required:"true"`
		Reset bool     `json:"reset"`
	}
	if e := decode(r, &body); e != nil {
		return e
	}
	if body.Types == nil {
		return invalidBody()
	}
	for _, kind := range body.Types {
		if !oneOf(kind, domain.SyncRequestTypes[:]...) {
			return invalidBody()
		}
	}
	started := false
	encoder := json.NewEncoder(w)
	encoder.SetEscapeHTML(false)
	// emit 同步编码 frame 并刷新到客户端；HTTP 写入自身施加背压，错误向用例传播。
	emit := func(frame domain.SyncFrame) error {
		if e := r.Context().Err(); e != nil {
			return e
		}
		data, e := syncPayload(frame)
		if e != nil {
			return e
		}
		if !started {
			w.Header().Set("Content-Type", "application/jsonlines+json")
			w.Header().Set("Cache-Control", "no-transform")
			w.WriteHeader(200)
			started = true
		}
		if e = encoder.Encode(struct {
			Type string `json:"type"`
			Data any    `json:"data"`
			Ack  string `json:"ack"`
		}{Type: frame.Type, Data: data, Ack: frame.Ack}); e != nil {
			return e
		}
		return http.NewResponseController(w).Flush()
	}
	e := s.sync.Stream(r.Context(), actor, domain.SyncRequest{Types: body.Types, Reset: body.Reset}, emit)
	if e != nil && started {
		return nil
	}
	return e
}

// syncPayload 将 frame 的受控领域载荷转为确切 DTO，未知载荷失败，不能原样序列化内部模型。
func syncPayload(frame domain.SyncFrame) (any, error) {
	switch value := frame.Data.(type) {
	case domain.SyncProjection:
		return value.JSON, nil
	case domain.SyncEmpty:
		return struct{}{}, nil
	case domain.SyncAssetDelete:
		return struct {
			AssetID string `json:"assetId"`
		}{AssetID: value.AssetID}, nil
	case domain.SyncUserDelete:
		return struct {
			UserID string `json:"userId"`
		}{UserID: value.UserID}, nil
	case domain.SyncAsset:
		a := value.Asset
		var thumbhash *string
		if a.Thumbhash != nil {
			encoded := base64.StdEncoding.EncodeToString(a.Thumbhash)
			thumbhash = &encoded
		}
		return syncAssetResponse{ID: a.ID, OwnerID: a.OwnerID, OriginalName: a.OriginalName, Thumbhash: thumbhash, Checksum: base64.StdEncoding.EncodeToString(a.Hash), FileCreatedAt: dateTime(a.FileCreatedAt), FileModifiedAt: dateTime(a.FileModifiedAt), CreatedAt: dateTime(a.CreatedAt), LocalDateTime: dateTime(a.LocalDateTime), Duration: a.Duration, Type: a.Type, DeletedAt: nullableDate(a.DeletedAt), Favorite: a.Favorite, Visibility: a.Visibility, LivePhotoVideoID: a.LivePhotoVideoID, StackID: value.StackID, LibraryID: a.LibraryID, Width: a.Width, Height: a.Height, Edited: a.Edited}, nil
	case domain.SyncEXIF:
		e := value.Value
		return syncEXIFResponse{AssetID: value.AssetID, ProfileDescription: value.ProfileDescription, FPS: value.FPS, exifResponse: exifResponse{Make: e.Make, Model: e.Model, Width: e.Width, Height: e.Height, Size: e.Size, Orientation: e.Orientation, OriginalAt: nullableDate(value.OriginalAt), ModifiedAt: nullableDate(value.ModifiedAt), TimeZone: e.TimeZone, LensModel: e.LensModel, FNumber: e.FNumber, FocalLength: e.FocalLength, ISO: e.ISO, ExposureTime: e.ExposureTime, Latitude: e.Latitude, Longitude: e.Longitude, City: e.City, State: e.State, Country: e.Country, Description: e.Description, ProjectionType: e.ProjectionType, Rating: e.Rating}}, nil
	case domain.SyncUser:
		u := value.User
		public := syncUserResponse{ID: u.ID, Name: u.Name, Email: u.Email, AvatarColor: u.AvatarColor, DeletedAt: nullableDate(u.DeletedAt), ProfileChangedAt: dateTime(u.ProfileChangedAt), HasProfileImage: u.ProfileImagePath != ""}
		if frame.Type == "UserV1" {
			return public, nil
		}
		oauth := u.OAuthID
		if frame.Type == "AuthUserV1" && oauth == nil {
			empty := ""
			oauth = &empty
		}
		return syncAuthUserResponse{syncUserResponse: public, Admin: u.IsAdmin, PIN: u.PIN, OAuthID: oauth, StorageLabel: u.StorageLabel, QuotaSize: u.QuotaSize, QuotaUsage: u.QuotaUsage}, nil
	}
	return nil, errors.New("unknown synchronization payload")
}
