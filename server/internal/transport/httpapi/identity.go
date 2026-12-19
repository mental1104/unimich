package httpapi

import (
	"bytes"
	"encoding/json"
	"errors"
	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/mental1104/immich/server/internal/application"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/observability"
	"github.com/mental1104/immich/server/internal/ports"
	"io"
	"net/http"
	"net/mail"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Server 把 HTTP 请求转换为应用用例；不持有数据库或 Redis 的具体连接。
type Server struct {
	geoFill            *application.GeoFill
	unifiedSearch      *application.UnifiedSearch
	framing            *application.Framing
	backupSync         *application.BackupSync
	contentProofs      *application.ContentProofs
	contentIndex       *application.ContentIndexAdmin
	nikonDecoder       ports.NikonDecoder
	photoEditCommitter *application.PhotoEditCommitter
	photoEditWriter    *application.PhotoEditWriter
	photoEdit          *application.PhotoEdit
	panorama           *application.Panorama
	smartSearch        *application.SmartSearch
	iphonePreparation  *application.IphonePreparation
	timelineDates      *application.TimelineDates
	sceneStacks        *application.SceneStacks
	futoAuth           *application.FutoAuth
	testEmails         *application.TestEmails
	emailPreviews      *application.EmailPreviews
	integrity          *application.Integrity
	userImages         *application.UserImages
	futoJobs           *application.FutoJobs
	futoOnboarding     *application.FutoOnboarding
	futoFilesystem     *application.FutoFilesystem
	futoSchedules      *application.FutoSchedules
	futoRepositories   *application.FutoRepositories
	futoIntegrations   *application.FutoIntegrations
	futoBackends       *application.FutoBackends
	futoConfig         *application.FutoConfiguration
	passkeys           *application.Passkeys
	oauth              *application.OAuth
	geodata            *application.Geodata
	licenses           *application.Licenses
	assetCopy          *application.AssetCopy
	assetOperations    *application.AssetOperations
	assetFiles         *application.AssetFiles
	maintenance        *application.Maintenance
	backups            *application.DatabaseBackups
	plugins            *application.Plugins
	ocr                *application.OCR
	workflows          *application.Workflows
	edits              *application.AssetEdits
	relations          *application.PeopleRelations
	faces              *application.Faces
	people             *application.People
	manualJobs         *application.ManualJobs
	libraries          *application.Libraries
	folders            *application.Folders
	duplicates         *application.Duplicates
	categories         *application.AlbumCategories
	presets            *application.SearchPresets
	notifications      *application.Notifications
	timeline           *application.Timeline
	memories           *application.Memories
	partners           *application.Partners
	activities         *application.Activities
	hls                *application.HLS
	serverInfo         *application.ServerInfo
	sharedLinks        *application.SharedLinks
	stacks             *application.Stacks
	tags               *application.Tags
	assetMetadata      *application.AssetMetadata
	assetUpdate        *application.AssetUpdate
	identity           *application.Identity
	albums             *application.Albums
	media              *application.Media
	assetRead          *application.AssetRead
	download           *application.Download
	sync               *application.Sync
	search             *application.Search
	assetLifecycle     *application.AssetLifecycle
	experimentalHLS    bool
}

// endpoint 是通过认证后的处理函数；w/r 为本次 HTTP 交换，actor 为已授权身份，返回稳定业务错误。
type endpoint func(w http.ResponseWriter, r *http.Request, actor domain.Actor) error

// registrationBody 保留必填字符串的缺失与空值区别，避免 Go 零值让非法 JSON 被悄悄接受。
type registrationBody struct {
	AvatarColor          *string `json:"avatarColor" nullable:"true"`
	Email                *string `json:"email"`
	Password             *string `json:"password"`
	Name                 *string `json:"name"`
	IsAdmin              bool    `json:"isAdmin"`
	ShouldChangePassword *bool   `json:"shouldChangePassword"`
	QuotaSize            *int64  `json:"quotaSizeInBytes" nullable:"true"`
	StorageLabel         *string `json:"storageLabel" nullable:"true"`
}

// userResponse 显式列出公开资料，保证密码、PIN 哈希和数据库内部 updateId 不进入响应。
type userResponse struct {
	ID               string `json:"id"`
	Email            string `json:"email"`
	Name             string `json:"name"`
	ProfileImagePath string `json:"profileImagePath"`
	AvatarColor      string `json:"avatarColor"`
	ProfileChangedAt string `json:"profileChangedAt"`
}

// adminUserResponse 保留当前用户及管理接口的既有字段、null 和毫秒日期格式。
type adminUserResponse struct {
	userResponse
	ClusterGroupID       string           `json:"clusterGroupId"`
	StorageLabel         *string          `json:"storageLabel"`
	ShouldChangePassword bool             `json:"shouldChangePassword"`
	IsAdmin              bool             `json:"isAdmin"`
	CreatedAt            string           `json:"createdAt"`
	DeletedAt            *string          `json:"deletedAt"`
	UpdatedAt            string           `json:"updatedAt"`
	OAuthID              string           `json:"oauthId"`
	QuotaSize            *int64           `json:"quotaSizeInBytes"`
	QuotaUsage           int64            `json:"quotaUsageInBytes"`
	Status               string           `json:"status"`
	License              *json.RawMessage `json:"license"`
}

// apiKeyResponse 是无凭据密钥 DTO；原始 secret 只在创建或轮换的独立响应中添加。
type apiKeyResponse struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	CreatedAt   string   `json:"createdAt"`
	UpdatedAt   string   `json:"updatedAt"`
	Permissions []string `json:"permissions"`
}

// New 将已装配的身份、资产、人物/面孔、管理与队列用例接入路由，不接管底层连接生命周期。
// people/faces/relations/edits/workflows 保留各自资源权限；experimentalHLS 控制增强 HLS 路由，未实现入口保持 404。
func New(photoEditWriter *application.PhotoEditWriter, photoEditCommitter *application.PhotoEditCommitter, photoEdit *application.PhotoEdit, panorama *application.Panorama, smartSearch *application.SmartSearch, iphonePreparation *application.IphonePreparation, timelineDates *application.TimelineDates, sceneStacks *application.SceneStacks, futoJobs *application.FutoJobs, futoOnboarding *application.FutoOnboarding, futoFilesystem *application.FutoFilesystem, futoSchedules *application.FutoSchedules, futoRepositories *application.FutoRepositories, futoIntegrations *application.FutoIntegrations, futoBackends *application.FutoBackends, futoConfig *application.FutoConfiguration, passkeys *application.Passkeys, oauth *application.OAuth, geodata *application.Geodata, licenses *application.Licenses, assetCopy *application.AssetCopy, assetOperations *application.AssetOperations, assetFiles *application.AssetFiles, identity *application.Identity, albums *application.Albums, media *application.Media, assetRead *application.AssetRead, download *application.Download, assetLifecycle *application.AssetLifecycle, search *application.Search, sync *application.Sync, assetUpdate *application.AssetUpdate, assetMetadata *application.AssetMetadata, tags *application.Tags, stacks *application.Stacks, sharedLinks *application.SharedLinks, serverInfo *application.ServerInfo, hls *application.HLS, activities *application.Activities, partners *application.Partners, memories *application.Memories, timeline *application.Timeline, notifications *application.Notifications, presets *application.SearchPresets, categories *application.AlbumCategories, duplicates *application.Duplicates, folders *application.Folders, libraries *application.Libraries, manualJobs *application.ManualJobs, people *application.People, faces *application.Faces, relations *application.PeopleRelations, edits *application.AssetEdits, workflows *application.Workflows, ocr *application.OCR, plugins *application.Plugins, backups *application.DatabaseBackups, maintenance *application.Maintenance, userImages *application.UserImages, integrity *application.Integrity, emailPreviews *application.EmailPreviews, testEmails *application.TestEmails, futoAuth *application.FutoAuth, experimentalHLS bool, backupSync *application.BackupSync, extensions ...any) http.Handler {
	s := &Server{photoEditWriter: photoEditWriter, photoEditCommitter: photoEditCommitter, photoEdit: photoEdit, panorama: panorama, smartSearch: smartSearch, iphonePreparation: iphonePreparation, timelineDates: timelineDates, sceneStacks: sceneStacks, futoAuth: futoAuth, testEmails: testEmails, emailPreviews: emailPreviews, integrity: integrity, userImages: userImages, futoJobs: futoJobs, futoOnboarding: futoOnboarding, futoFilesystem: futoFilesystem, futoSchedules: futoSchedules, futoRepositories: futoRepositories, futoIntegrations: futoIntegrations, futoBackends: futoBackends, futoConfig: futoConfig, passkeys: passkeys, oauth: oauth, geodata: geodata, licenses: licenses, assetCopy: assetCopy, assetOperations: assetOperations, assetFiles: assetFiles, maintenance: maintenance, backups: backups, plugins: plugins, ocr: ocr, workflows: workflows, edits: edits, relations: relations, faces: faces, people: people, manualJobs: manualJobs, libraries: libraries, folders: folders, duplicates: duplicates, categories: categories, presets: presets, notifications: notifications, timeline: timeline, memories: memories, partners: partners, activities: activities, hls: hls, serverInfo: serverInfo, sharedLinks: sharedLinks, stacks: stacks, tags: tags, assetMetadata: assetMetadata, identity: identity, albums: albums, media: media, assetRead: assetRead, download: download, assetLifecycle: assetLifecycle, search: search, sync: sync, assetUpdate: assetUpdate, experimentalHLS: experimentalHLS}
	// 扩展仅由启动装配提供，不能从 HTTP 动态注册；旧调用仍保持缺省停用。
	for _, extension := range extensions {
		switch value := extension.(type) {
		case *application.Framing:
			s.framing = value
		case *application.GeoFill:
			s.geoFill = value
		case *application.UnifiedSearch:
			s.unifiedSearch = value
		case *application.ContentProofs:
			s.contentProofs = value
		case *application.ContentIndexAdmin:
			s.contentIndex = value
		case ports.NikonDecoder:
			s.nikonDecoder = value
		}
	}
	s.backupSync = backupSync
	r := chi.NewRouter()
	r.Use(observability.RouteTemplate)
	r.Use(jsonBodyGuard)
	r.Use(expressRouteDefaults)
	// Express为未显式注册HEAD的GET提供同路由；保留r.Method供文件、JSON及鉴权返回同一响应头。
	r.Use(middleware.GetHead)
	r.Use(photoEditResponses)
	if s.backupSync != nil {
		s.route(r, "POST", "/api/fork/backup-sync/lease", "asset.upload", false, s.backupSyncLease)
	}
	s.panoramaRoutes(r)
	s.nikonRoutes(r)
	s.photoEditRoutes(r)
	s.geoFillRoutes(r)
	s.framingRoutes(r)
	s.contentProofRoutes(r)
	s.contentIndexRoutes(r)
	s.route(r, "POST", "/api/search/smart", "asset.read", false, s.searchSmart)
	s.route(r, "POST", "/api/fork/search/smart", "asset.read", false, s.searchForkSmart)
	if s.unifiedSearch != nil {
		s.route(r, "GET", "/api/admin/fork/semantic", "queue.read", true, s.semanticControl)
		s.route(r, "PUT", "/api/admin/fork/semantic", "queue.update", true, s.semanticControl)
		s.route(r, "PUT", "/api/fork/search/feedback", "asset.update", false, s.semanticFeedback)
		s.route(r, "POST", "/api/fork/search/unified", "asset.read", false, s.searchUnified)
		s.route(r, "POST", "/api/fork/search/transcript/{id}", "asset.read", false, s.searchUnified)
		s.route(r, "DELETE", "/api/fork/search/unified", "asset.read", false, s.cancelUnifiedSearch)
	}
	s.route(r, "POST", "/api/fork/scene-stacks/query", "asset.read", false, s.querySceneStacks)
	s.route(r, "GET", "/api/admin/fork/scene-progress", "queue.read", true, s.sceneProgress)
	s.route(r, "POST", "/api/fork/photo-versions/query", "stack.read", false, s.queryPhotoVersions)
	s.route(r, "GET", "/api/admin/fork/pipeline", "queue.read", true, s.getPipelinePolicy)
	s.route(r, "PUT", "/api/admin/fork/pipeline/{name}", "queue.update", true, s.commandPipeline)
	s.route(r, "GET", "/api/admin/fork/iphone-backup", "queue.read", true, s.iphonePreparationProgress)
	s.route(r, "PUT", "/api/admin/fork/iphone-backup", "queue.update", true, s.iphonePreparationCommand)
	s.route(r, "GET", "/api/admin/fork/timeline-date", "queue.read", true, s.timelineDateProgress)
	s.route(r, "PUT", "/api/admin/fork/timeline-date", "queue.update", true, s.timelineDateCommand)
	s.integrityRoutes(r)
	s.futoAuthRoutes(r)
	s.route(r, "POST", "/api/admin/notifications/test-email", "notification.create", true, s.sendTestEmail)
	s.route(r, "POST", "/api/admin/notifications/templates/{name}", "notification.create", true, s.emailTemplatePreview)
	s.route(r.With(expressFileJSONResponse), "POST", "/api/users/profile-image", "userProfileImage.update", false, s.createUserProfileImage)
	s.route(r.With(expressFileJSONResponse), "GET", "/api/users/{id}/profile-image", "userProfileImage.read", false, s.userProfileImage)
	s.route(r.With(expressFileJSONResponse), "HEAD", "/api/users/{id}/profile-image", "userProfileImage.read", false, s.userProfileImage)
	s.route(r.With(expressFileJSONResponse), "DELETE", "/api/users/profile-image", "userProfileImage.delete", false, s.deleteUserProfileImage)
	s.route(r, "POST", "/api/search/metadata", "asset.read", false, s.searchMetadata)
	s.route(r, "POST", "/api/fork/search/collection", "asset.read", false, s.searchCollection)
	s.exploreRoutes(r)
	s.route(r, "POST", "/api/fork/search/suggest-prefixes", "asset.read", false, s.suggestPrefixes)
	s.route(r, "GET", "/api/search/person", "person.read", false, s.searchPeopleByName)
	s.route(r, "GET", "/api/search/suggestions", "asset.read", false, s.searchSuggestions)
	s.route(r, "GET", "/api/search/cities", "asset.read", false, s.searchCityAssets)
	s.route(r, "GET", "/api/search/explore", "asset.read", false, s.searchExplore)
	s.route(r, "POST", "/api/search/statistics", "asset.statistics", false, s.searchStatistics)
	s.route(r, "POST", "/api/fork/albums/media", "asset.statistics", false, s.albumMedia)
	s.route(r, "POST", "/api/search/random", "asset.read", false, s.searchRandom)
	s.route(r, "POST", "/api/search/large-assets", "asset.read", false, s.searchLargeAssets)
	r.Get("/api/server/ping", s.ping)
	r.Get("/api/server/version", s.version)
	r.Get("/.well-known/immich", s.wellKnown)
	r.Post("/api/auth/admin-sign-up", s.signup)
	r.Post("/api/auth/login", s.login)
	s.route(r, "GET", "/api/users/me", "user.read", false, s.me)
	s.route(r, "GET", "/api/admin/users", "adminUser.read", true, s.users)
	s.route(r, "POST", "/api/admin/users", "adminUser.create", true, s.createUser)
	s.route(r, "GET", "/api/admin/users/{id}", "adminUser.read", true, s.user)
	s.route(r, "PUT", "/api/users/me", "user.update", false, s.updateMe)
	s.route(r, "PATCH", "/api/users/me", "user.update", false, s.updateMe)
	s.route(r, "POST", "/api/auth/validateToken", "", false, s.validate)
	s.route(r, "GET", "/api/auth/status", "all", false, s.authStatus)
	s.route(r, "POST", "/api/auth/logout", "all", false, s.logout)
	s.route(r, "POST", "/api/auth/change-password", "auth.changePassword", false, s.changePassword)
	s.route(r, "POST", "/api/api-keys", "apiKey.create", false, s.createKey)
	s.route(r, "GET", "/api/api-keys", "apiKey.read", false, s.keys)
	s.route(r, "GET", "/api/api-keys/me", "", false, s.currentKey)
	s.route(r, "GET", "/api/api-keys/{id}", "apiKey.read", false, s.key)
	s.route(r, "PUT", "/api/api-keys/{id}", "apiKey.update", false, s.updateKey)
	s.route(r, "PATCH", "/api/api-keys/{id}", "apiKey.update", false, s.updateKey)
	s.route(r, "POST", "/api/api-keys/{id}/rotate", "apiKey.rotate", false, s.rotateKey)
	s.route(r, "DELETE", "/api/api-keys/{id}", "apiKey.delete", false, s.deleteKey)
	s.hlsRoutes(r)
	s.serverInfoRoutes(r)
	s.licenseRoutes(r)
	s.geodataRoutes(r)
	s.oauthRoutes(r)
	s.passkeyRoutes(r)
	s.futoConfigRoutes(r)
	s.futoBackendRoutes(r)
	s.futoIntegrationRoutes(r)
	s.futoScheduleRoutes(r)
	s.futoFilesystemRoutes(r)
	s.futoOnboardingRoutes(r)
	s.futoJobRoutes(r)
	s.futoRepositoryRoutes(r)
	s.userRoutes(r)
	s.albumRoutes(r)
	s.activityRoutes(r)
	s.partnerRoutes(r)
	s.memoryRoutes(r)
	s.timelineRoutes(r)
	s.notificationRoutes(r)
	s.searchPresetRoutes(r)
	s.albumCategoryRoutes(r)
	s.duplicateRoutes(r)
	s.folderRoutes(r)
	s.libraryRoutes(r)
	s.manualJobRoutes(r)
	s.assetReadRoutes(r)
	s.assetFileRoutes(r)
	s.assetOperationRoutes(r)
	s.assetCopyRoutes(r)
	s.downloadRoutes(r)
	s.assetLifecycleRoutes(r)
	s.assetUpdateRoutes(r)
	s.assetMetadataRoutes(r)
	s.tagRoutes(r)
	s.peopleRoutes(r)
	s.peopleRelationRoutes(r)
	s.assetEditRoutes(r)
	s.workflowRoutes(r)
	s.ocrRoutes(r)
	s.pluginRoutes(r)
	s.databaseBackupRoutes(r)
	s.maintenanceRoutes(r)
	s.faceRoutes(r)
	s.stackRoutes(r)
	s.sharedLinkRoutes(r)
	s.syncRoutes(r)
	s.route(r, "POST", "/api/assets", "asset.upload", false, s.uploadMedia)
	r.NotFound(s.notFound)
	r.MethodNotAllowed(s.notFound)
	return r
}

// route 在 r 注册 method/path；permission 和 admin 由 owning controller 确定，next 只接收已授权身份。
// 匹配后的路径参数先按原URI规则解码一次，非法编码在鉴权前结束，不改变请求URL或路由结构。
func (s *Server) route(router chi.Router, method, path, permission string, admin bool, next endpoint) {
	router.MethodFunc(method, path, func(w http.ResponseWriter, r *http.Request) {
		if !expressRouteParameters(w, r) {
			return
		}
		// 维护表仅复用 FUTO 路由；原全局 MaintenanceAuthGuard 不接受普通登录或 API Key。
		if s.maintenance != nil && s.maintenance.Active() {
			_, err := s.maintenance.Login(maintenanceCookie(r))
			if err == nil {
				rawError := next(w, r, domain.Actor{User: domain.User{IsAdmin: true}})
				observability.RecordError(r.Context(), rawError)
				err = controllerError(rawError, method, path, true)
			}
			if err != nil {
				writeError(w, err)
			}
			return
		}
		session, key := credentials(r)
		var actor domain.Actor
		var err error
		shareKey, slug := sharedCredentials(r)
		if shareKey != "" || slug != "" {
			actor, err = s.sharedLinks.Authenticate(r.Context(), shareKey, slug)
			if err == nil && !sharedRouteEnabled(method, path) {
				err = &domain.Fault{Kind: domain.Forbidden, Message: "Forbidden"}
			}
		} else {
			actor, err = s.identity.Authenticate(r.Context(), session, key)
		}
		if err == nil {
			err = s.identity.Authorize(actor, permission, admin)
		}
		if err == nil {
			rawError := next(w, r, actor)
			observability.RecordError(r.Context(), rawError)
			err = controllerError(rawError, method, path, false)
		}
		if err != nil {
			writeError(w, err)
		}
	})
}

// credentials 从 r 按现有服务优先级提取 session/API Key；原始凭据不写日志或响应。
func credentials(r *http.Request) (string, string) {
	session := r.Header.Get("x-immich-user-token")
	if session == "" {
		session = r.Header.Get("x-immich-session-token")
	}
	if session == "" {
		session = r.URL.Query().Get("sessionKey")
	}
	if session == "" {
		parts := strings.SplitN(r.Header.Get("Authorization"), " ", 2)
		if len(parts) == 2 && strings.EqualFold(parts[0], "bearer") {
			session = parts[1]
		}
	}
	if session == "" {
		if cookie, err := r.Cookie("immich_access_token"); err == nil {
			session = cookie.Value
		}
	}
	key := r.Header.Get("x-api-key")
	if key == "" {
		key = r.URL.Query().Get("apiKey")
	}
	return session, key
}

// writeJSON 向w写原文本JSON编码的status/value；204无正文，DTO编码失败在写头前改为固定500封套。
func writeJSON(w http.ResponseWriter, status int, value any) {
	if status == 204 {
		w.WriteHeader(status)
		return
	}
	raw, err := domain.FutoJSON(value)
	if err != nil {
		observability.RecordHTTPError(w, err)
		status, raw = 500, json.RawMessage(`{"message":"Internal server error"}`)
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_, _ = w.Write(raw)
}

// writeError 把 err 映射为既有错误封套，未知内部错误只返回固定消息，不泄漏数据库或凭据。
func writeError(w http.ResponseWriter, err error) {
	observability.RecordHTTPError(w, err)
	var validation *domain.ValidationFault
	if errors.As(err, &validation) {
		writeJSON(w, 400, struct {
			Message string                   `json:"message"`
			Errors  []domain.ValidationIssue `json:"errors"`
		}{"Validation failed", validation.Issues})
		return
	}
	status := 500
	message := "Internal server error"
	var fault *domain.Fault
	if errors.As(err, &fault) {
		message = fault.Message
		switch fault.Kind {
		case domain.Conflict:
			status = 409
		case domain.Invalid:
			status = 400
		case domain.Unauthenticated:
			status = 401
		case domain.Forbidden:
			status = 403
		case domain.Missing:
			status = 404
		case domain.TooLarge:
			status = 413
		case domain.GatewayTimeout:
			status = 504
		case domain.Unavailable:
			status = 503
		}
	}
	writeJSON(w, status, struct {
		Message string `json:"message"`
	}{message})
}

// invalidBody 返回稳定的校验失败业务错误，不把请求内容写入诊断。
func invalidBody() error { return &domain.Fault{Kind: domain.Invalid, Message: "Validation failed"} }

// decode 只把 r 的一个 JSON 对象解码到 dst；拒绝无效语法、多份 JSON 和超过 10MiB 的身份请求。
// dst 必须是指向具体 DTO 的指针；调用者负责检查 DTO 的业务约束。
func decode(r *http.Request, dst any) error {
	data, parsed := r.Context().Value(parsedBodyJSONKey{}).([]byte)
	var e error
	if !parsed {
		data, e = io.ReadAll(io.LimitReader(r.Body, 10*1024*1024+1))
	}
	if e != nil {
		return invalidBody()
	}
	if !parsed && len(data) > 10*1024*1024 {
		return &domain.Fault{Kind: domain.TooLarge, Message: "request entity too large"}
	}
	if !json.Valid(data) {
		return invalidBody()
	}
	if issues := dtoRequiredIssues(data, reflect.TypeOf(dst), []any{}); len(issues) > 0 {
		return hlsValidation(issues)
	}
	normalized, e := normalizeDTOJSON(data, reflect.TypeOf(dst))
	if e != nil {
		return e
	}
	if e = json.Unmarshal(normalized, dst); e != nil {
		return invalidBody()
	}
	return nil
}

// normalizeDTOJSON 按 target 的具体 DTO 精确匹配字段名并过滤未知字段，避免 Go 默认忽略大小写造成兼容差异。
// data 为合法 JSON；返回规范化 JSON 或校验错误，RawMessage/nullable 标签保留明确允许的 null。
func normalizeDTOJSON(data json.RawMessage, target reflect.Type) (json.RawMessage, error) {
	for target.Kind() == reflect.Pointer {
		target = target.Elem()
	}
	if target == reflect.TypeOf(json.RawMessage{}) {
		return data, nil
	}
	if bytes.Equal(bytes.TrimSpace(data), []byte("null")) {
		return nil, invalidBody()
	}
	if target.Kind() == reflect.Struct {
		var values map[string]json.RawMessage
		if e := json.Unmarshal(data, &values); e != nil {
			return nil, invalidBody()
		}
		result := make(map[string]json.RawMessage)
		for i := 0; i < target.NumField(); i++ {
			field := target.Field(i)
			name := strings.Split(field.Tag.Get("json"), ",")[0]
			if name == "" || name == "-" {
				continue
			}
			value, exists := values[name]
			if !exists {
				continue
			}
			if field.Tag.Get("nullable") == "true" && bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
				result[name] = value
				continue
			}
			normalized, e := normalizeDTOJSON(value, field.Type)
			if e != nil {
				return nil, e
			}
			result[name] = normalized
		}
		return json.Marshal(result)
	}
	if target.Kind() == reflect.Slice && target.Elem().Kind() != reflect.Uint8 {
		var values []json.RawMessage
		if e := json.Unmarshal(data, &values); e != nil {
			return nil, invalidBody()
		}
		result := make([]json.RawMessage, len(values))
		for i, value := range values {
			normalized, e := normalizeDTOJSON(value, target.Elem())
			if e != nil {
				return nil, e
			}
			result[i] = normalized
		}
		return json.Marshal(result)
	}
	return data, nil
}

// normalizedEmail 把 email 转为现有协议的小写去空白形式，返回格式有效性，不接受带显示名的地址。
func normalizedEmail(email *string) (string, bool) {
	if email == nil {
		return "", false
	}
	value := strings.ToLower(strings.TrimSpace(*email))
	address, err := mail.ParseAddress(value)
	return value, err == nil && address.Address == value && strings.Contains(value, "@")
}

// dateTime 把 t 转为与 JavaScript Date.toJSON 相同的 UTC 毫秒格式。
func dateTime(t time.Time) string { return t.UTC().Format("2006-01-02T15:04:05.000Z") }

// userDTO 把 user 转为公开资料；默认头像色按邮箱 Unicode 码点求和，与原服务一致。
func userDTO(user domain.User) userResponse {
	colors := []string{"primary", "pink", "red", "yellow", "blue", "green", "purple", "orange", "gray", "amber"}
	sum := 0
	for _, r := range user.Email {
		sum += int(r)
	}
	color := colors[sum%len(colors)]
	if user.AvatarColor != nil {
		color = *user.AvatarColor
	}
	profileChanged := dateTime(user.ProfileChangedAt)
	if user.ProfileChangedText != "" {
		profileChanged = user.ProfileChangedText
	}
	return userResponse{ID: user.ID, Email: user.Email, Name: user.Name, ProfileImagePath: user.ProfileImagePath, AvatarColor: color, ProfileChangedAt: profileChanged}
}

// adminDTO 把 user 转为管理资料且排除密码；许可来自身份存储的原 metadata 映射。
func adminDTO(user domain.User) adminUserResponse {
	result := adminUserResponse{userResponse: userDTO(user), ClusterGroupID: user.ClusterGroupID, StorageLabel: user.StorageLabel, ShouldChangePassword: user.ShouldChangePassword, IsAdmin: user.IsAdmin, CreatedAt: dateTime(user.CreatedAt), UpdatedAt: dateTime(user.UpdatedAt), QuotaSize: user.QuotaSize, QuotaUsage: user.QuotaUsage, Status: user.Status}
	if len(user.License) > 0 {
		value := user.License
		result.License = &value
	}
	if user.DeletedAt != nil {
		v := dateTime(*user.DeletedAt)
		result.DeletedAt = &v
	}
	if user.OAuthID != nil {
		result.OAuthID = *user.OAuthID
	}
	return result
}

// keyDTO 把 key 转为不含摘要的协议元数据，保留权限列表顺序。
func keyDTO(key domain.APIKey) apiKeyResponse {
	return apiKeyResponse{ID: key.ID, Name: key.Name, CreatedAt: dateTime(key.CreatedAt), UpdatedAt: dateTime(key.UpdatedAt), Permissions: key.Permissions}
}

// ping 是已运行 Go HTTP 进程的公开探测；w/r 为本次请求，不读取业务数据。
func (s *Server) ping(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, 200, struct {
		Res string `json:"res"`
	}{"pong"})
}

// version 返回本次移植所兼容的官方版本，w/r 为本次请求；不将 Go 工具链版本伪装成客户端协议版本。
func (s *Server) version(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, 200, struct {
		Major        int     `json:"major"`
		Minor        int     `json:"minor"`
		Patch        int     `json:"patch"`
		Prerelease   *string `json:"prerelease"`
		FeatureLevel int     `json:"featureLevel"`
	}{3, 4, 2, nil, 2})
}

// wellKnown 返回 API 的公开发现路径，w/r 为本次请求；路径保持官方客户端兼容。
func (s *Server) wellKnown(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, 200, struct {
		API struct {
			Endpoint string `json:"endpoint"`
		} `json:"api"`
	}{API: struct {
		Endpoint string `json:"endpoint"`
	}{"/api"}})
}

// notFound 对没有实现的method/raw URL返回真实404；普通/维护的Nest前缀及排除端点保留JSON，其余保留Express最终HTML。
// Nest前缀通配层先拒绝非法URI参数，维护模式同样适用；不冒充已实现路由或向HTML插入未转义路径。
func (s *Server) notFound(w http.ResponseWriter, r *http.Request) {
	if expressNotFoundJSON(r.URL.EscapedPath()) && expressUnknownURIError(w, r) {
		return
	}
	message := "Cannot " + r.Method + " " + r.URL.RequestURI()
	if !expressNotFoundJSON(r.URL.EscapedPath()) {
		// Express finalhandler只显示编码后的pathname；查询串只出现在Nest的JSON错误中。
		message = "Cannot " + r.Method + " " + r.URL.EscapedPath()
		body := []byte("<!DOCTYPE html>\n<html lang=\"en\">\n<head>\n<meta charset=\"utf-8\">\n<title>Error</title>\n</head>\n<body>\n<pre>" + webEscape(message) + "</pre>\n</body>\n</html>\n")
		w.Header().Set("Content-Security-Policy", "default-src 'none'")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Content-Length", strconv.Itoa(len(body)))
		// 原 compression 在 HEAD 结束前仍发布协商头，即使正文低于压缩阈值。
		w.Header().Set("Vary", "Accept-Encoding")
		stream := photoEditCompression(w, r, int64(len(body)))
		w.WriteHeader(404)
		if stream != nil {
			_ = http.NewResponseController(w).Flush()
		}
		if r.Method == "HEAD" {
			return
		}
		if stream != nil {
			_, _ = stream.Write(body)
			_ = stream.Close()
		} else {
			_, _ = w.Write(body)
		}
		return
	}
	photoEditResponses(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = writePhotoEditJSON(w, 404, struct {
			Message string `json:"message"`
		}{message})
	})).ServeHTTP(w, r)
}

// registration 将 body 转换成应用层输入；必填字段在边界验证，first 限定首次管理员属性。
func registration(body registrationBody, first bool) (application.Registration, error) {
	email, ok := normalizedEmail(body.Email)
	if !ok || body.Password == nil || body.Name == nil {
		return application.Registration{}, invalidBody()
	}
	if body.AvatarColor != nil && !validAvatarColor(*body.AvatarColor) {
		return application.Registration{}, invalidBody()
	}
	change := true
	if body.ShouldChangePassword != nil {
		change = *body.ShouldChangePassword
	}
	result := application.Registration{AvatarColor: body.AvatarColor, Email: email, Password: *body.Password, Name: *body.Name, Admin: body.IsAdmin, ShouldChangePassword: change, QuotaSize: body.QuotaSize, StorageLabel: body.StorageLabel}
	if result.StorageLabel != nil {
		value := storageLabel(*result.StorageLabel)
		result.StorageLabel = &value
	}
	if first {
		result.Admin = true
		label := "admin"
		result.StorageLabel = &label
	}
	return result, nil
}

// signup 按原顺序验证setup门禁、DTO和首次注册；w/r为本次请求，数据库锁仍保护并发唯一性。
func (s *Server) signup(w http.ResponseWriter, r *http.Request) {
	err := s.serverInfo.RequireSetupAvailable(r.Context())
	var input application.Registration
	if err == nil {
		input, err = signupRegistration(r)
	}
	if err != nil {
		writeError(w, err)
		return
	}
	user, err := s.identity.SignUpAdmin(r.Context(), input)
	if err != nil {
		writeError(w, controllerError(err, "POST", "/api/auth/admin-sign-up", false))
		return
	}
	writeJSON(w, 201, adminDTO(user))
}

// login 校验 r 中的凭据并设置既有三个 Cookie；原始 token 只返回给发起登录的客户端。
func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	email, password, err := loginCredentials(r)
	if err != nil {
		writeError(w, err)
		return
	}
	if err = s.serverInfo.RequirePasswordLogin(r.Context()); err != nil {
		writeError(w, err)
		return
	}
	result, err := s.identity.Login(r.Context(), email, password, r.Header.Get("devicetype"), r.Header.Get("devicemodel"))
	if err != nil {
		writeError(w, err)
		return
	}
	for _, cookie := range []http.Cookie{{Name: "immich_access_token", Value: result.Token, HttpOnly: true}, {Name: "immich_auth_type", Value: "password", HttpOnly: true}, {Name: "immich_is_authenticated", Value: "true"}} {
		cookie.Path = "/"
		cookie.SameSite = http.SameSiteLaxMode
		cookie.Secure = futoRequestSecure(r)
		cookie.MaxAge = 400 * 24 * 3600
		cookie.Expires = time.Now().Add(400 * 24 * time.Hour)
		http.SetCookie(w, &cookie)
	}
	user := result.User
	writeJSON(w, 201, struct {
		AccessToken          string `json:"accessToken"`
		UserID               string `json:"userId"`
		UserEmail            string `json:"userEmail"`
		Name                 string `json:"name"`
		ProfileImagePath     string `json:"profileImagePath"`
		IsAdmin              bool   `json:"isAdmin"`
		ShouldChangePassword bool   `json:"shouldChangePassword"`
		IsOnboarded          bool   `json:"isOnboarded"`
	}{result.Token, user.ID, user.Email, user.Name, user.ProfileImagePath, user.IsAdmin, user.ShouldChangePassword, result.Onboarded})
}

// me 返回 actor 的管理资料，w/r 为当前请求，身份来自每次实际数据库认证。
func (s *Server) me(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	writeJSON(w, 200, adminDTO(actor.User))
	return nil
}

// users 返回真实用户列表；w/r 为本次请求，actor 已在路由边界验证管理员身份。
func (s *Server) users(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	users, err := s.identity.Users(r.Context(), actor)
	if err != nil {
		return err
	}
	result := make([]adminUserResponse, 0, len(users))
	for _, u := range users {
		result = append(result, adminDTO(u))
	}
	writeJSON(w, 200, result)
	return nil
}

// createUser 把 r 的注册 DTO 交给账号用例，actor 已通过管理员权限检查，返回新持久化用户。
func (s *Server) createUser(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	var body registrationBody
	if err := decode(r, &body); err != nil {
		return err
	}
	input, err := registration(body, false)
	if err != nil {
		return err
	}
	user, err := s.identity.CreateUser(r.Context(), actor, input)
	if err != nil {
		return err
	}
	writeJSON(w, 201, adminDTO(user))
	return nil
}

// validID 检查 value 是否为协议要求的 UUID v4，禁止非法值到达 PostgreSQL 类型转换。
func validID(value string) bool {
	return regexp.MustCompile(`(?i)^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`).MatchString(value)
}

// user 返回 r 路径 id 的用户；actor 已授权管理查询，不存在按原服务返回业务错误。
func (s *Server) user(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	id := chi.URLParam(r, "id")
	if !validID(id) {
		return invalidBody()
	}
	user, err := s.identity.User(r.Context(), actor, id)
	if errors.Is(err, ports.ErrNotFound) {
		return &domain.Fault{Kind: domain.Invalid, Message: "User not found"}
	}
	if err != nil {
		return err
	}
	writeJSON(w, 200, adminDTO(user))
	return nil
}

// updateMe 为 actor 更新 r 中明确提供的资料字段，返回数据库持久化后的资料。
func (s *Server) updateMe(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	var body struct {
		Name        *string         `json:"name"`
		Email       *string         `json:"email"`
		Password    *string         `json:"password"`
		AvatarColor json.RawMessage `json:"avatarColor"`
	}
	if err := decode(r, &body); err != nil {
		return err
	}
	if body.Email != nil {
		value, ok := normalizedEmail(body.Email)
		if !ok {
			return invalidBody()
		}
		body.Email = &value
	}
	var color *string
	if len(body.AvatarColor) > 0 {
		if err := json.Unmarshal(body.AvatarColor, &color); err != nil {
			return invalidBody()
		}
		if color != nil {
			valid := false
			for _, known := range []string{"primary", "pink", "red", "yellow", "blue", "green", "purple", "orange", "gray", "amber"} {
				if *color == known {
					valid = true
					break
				}
			}
			if !valid {
				return invalidBody()
			}
		}
	}
	user, err := s.identity.UpdateProfile(r.Context(), actor, application.ProfileChange{Name: body.Name, Email: body.Email, Password: body.Password, AvatarColor: color, SetAvatarColor: len(body.AvatarColor) > 0})
	if err != nil {
		return err
	}
	writeJSON(w, 200, adminDTO(user))
	return nil
}

// validate 对已验证的 actor 返回认证有效，w/r 为本次请求，不创建新会话。
func (s *Server) validate(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	writeJSON(w, 200, struct {
		AuthStatus bool `json:"authStatus"`
	}{true})
	return nil
}

// authStatus 返回 actor 的真实密码、PIN 和会话到期状态，w/r 为本次请求。
func (s *Server) authStatus(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	var result struct {
		PIN          bool    `json:"pinCode"`
		Password     bool    `json:"password"`
		Elevated     bool    `json:"isElevated"`
		ExpiresAt    *string `json:"expiresAt,omitempty"`
		PINExpiresAt *string `json:"pinExpiresAt,omitempty"`
	}
	result.PIN = actor.User.PIN != nil
	result.Password = actor.User.Password != nil
	if actor.Session != nil {
		session := actor.Session
		result.Elevated = session.PINExpiresAt != nil && session.PINExpiresAt.After(time.Now())
		if session.ExpiresAt != nil {
			v := dateTime(*session.ExpiresAt)
			result.ExpiresAt = &v
		}
		if session.PINExpiresAt != nil {
			v := dateTime(*session.PINExpiresAt)
			result.PINExpiresAt = &v
		}
	}
	writeJSON(w, 200, result)
	return nil
}

// logout 删除 actor 会话后清除三个登录 Cookie；w/r 为本次请求，不删除账号或 API Key。
func (s *Server) logout(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	providerToken, err := s.oauth.SessionIDToken(r.Context(), actor)
	if err != nil {
		return err
	}
	if err := s.identity.Logout(r.Context(), actor); err != nil {
		return err
	}
	redirect, err := s.oauth.LogoutRedirect(r.Context(), oauthCookieValue(r, "immich_auth_type"), providerToken)
	if err != nil {
		return err
	}
	for _, name := range []string{"immich_access_token", "immich_auth_type", "immich_is_authenticated"} {
		// 原Express clearCookie只设置Path及过去的Expires，不额外发布Max-Age。
		http.SetCookie(w, &http.Cookie{Name: name, Path: "/", Expires: time.Unix(0, 0)})
	}
	writeJSON(w, 200, struct {
		Successful  bool   `json:"successful"`
		RedirectURI string `json:"redirectUri"`
	}{true, redirect})
	return nil
}

// changePassword 先按原DTO校验r，再核对actor旧密码并撤销其他会话；原监听器忽略invalidateSessions值，继续保留该行为。
func (s *Server) changePassword(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	old, next, err := passwordChangeInput(r)
	if err != nil {
		return err
	}
	user, err := s.identity.ChangePassword(r.Context(), actor, old, next)
	if err != nil {
		return err
	}
	writeJSON(w, 200, adminDTO(user))
	return nil
}

// createKey 创建 actor 的权限受限凭据；w/r 为请求，响应只有本次包含 secret。
func (s *Server) createKey(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	body, err := keyInput(r, true)
	if err != nil {
		return err
	}
	name := ""
	if body.Name != nil {
		name = *body.Name
	}
	key, secret, err := s.identity.CreateKey(r.Context(), actor, name, body.Permissions)
	if err != nil {
		return err
	}
	writeKeySecret(w, key, secret)
	return nil
}

// writeKeySecret 向 w 返回 key 元数据和一次性 secret，同时保留 deprecated apiKey 嵌套字段。
func writeKeySecret(w http.ResponseWriter, key domain.APIKey, secret string) {
	dto := keyDTO(key)
	writeJSON(w, 201, struct {
		apiKeyResponse
		Secret string         `json:"secret"`
		APIKey apiKeyResponse `json:"apiKey"`
	}{dto, secret, dto})
}

// keys 返回 actor 的全部密钥元数据；w/r 为本次请求，不返回凭据。
func (s *Server) keys(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	keys, err := s.identity.Keys(r.Context(), actor)
	if err != nil {
		return err
	}
	result := make([]apiKeyResponse, 0, len(keys))
	for _, k := range keys {
		result = append(result, keyDTO(k))
	}
	writeJSON(w, 200, result)
	return nil
}

// currentKey 返回 actor 使用的密钥元数据，普通会话调用得到明确禁止错误。
func (s *Server) currentKey(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	if actor.Key == nil {
		return &domain.Fault{Kind: domain.Forbidden, Message: "Not authenticated with an API Key"}
	}
	writeJSON(w, 200, keyDTO(*actor.Key))
	return nil
}

// key 返回 r 路径中 actor 拥有的密钥，跨账号与不存在返回相同业务错误。
func (s *Server) key(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	id := chi.URLParam(r, "id")
	if !validID(id) {
		return invalidBody()
	}
	key, err := s.identity.Key(r.Context(), actor, id)
	if errors.Is(err, ports.ErrNotFound) {
		return &domain.Fault{Kind: domain.Invalid, Message: "API Key not found"}
	}
	if err != nil {
		return err
	}
	writeJSON(w, 200, keyDTO(key))
	return nil
}

// updateKey 根据 r 更新 actor 拥有的密钥，调用者不得扩大自身不具有的权限。
func (s *Server) updateKey(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	id := chi.URLParam(r, "id")
	if !validID(id) {
		return invalidBody()
	}
	body, err := keyInput(r, false)
	if err != nil {
		return err
	}
	// 所有权和授予上限由用例按原顺序检查，传输层不能提前返回另一种拒绝原因。
	key, err := s.identity.UpdateKey(r.Context(), actor, id, domain.APIKeyPatch{Name: body.Name, Permissions: body.Permissions})
	if errors.Is(err, ports.ErrNotFound) {
		return &domain.Fault{Kind: domain.Invalid, Message: "API Key not found"}
	}
	if err != nil {
		return err
	}
	writeJSON(w, 200, keyDTO(key))
	return nil
}

// rotateKey 更换 r 指定且属于 actor 的密钥凭据，成功后旧凭据立即失效。
func (s *Server) rotateKey(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	id := chi.URLParam(r, "id")
	if !validID(id) {
		return invalidBody()
	}
	key, secret, err := s.identity.RotateKey(r.Context(), actor, id)
	if err != nil {
		return err
	}
	writeKeySecret(w, key, secret)
	return nil
}

// deleteKey 删除 r 指定且属于 actor 的密钥；跨账号与不存在均返回相同业务错误。
func (s *Server) deleteKey(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	id := chi.URLParam(r, "id")
	if !validID(id) {
		return invalidBody()
	}
	deleted, err := s.identity.DeleteKey(r.Context(), actor, id)
	if err != nil {
		return err
	}
	if !deleted {
		return &domain.Fault{Kind: domain.Invalid, Message: "API Key not found"}
	}
	writeJSON(w, 204, nil)
	return nil
}
