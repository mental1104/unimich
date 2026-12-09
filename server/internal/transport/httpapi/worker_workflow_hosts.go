package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"

	"github.com/mental1104/immich/server/internal/application"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
)

// WorkerWorkflowHosts 复用现有相册/标签应用及响应映射，作为插件内宿主调用而非新增 HTTP API。
type WorkerWorkflowHosts struct {
	albums *application.Albums
	tags   *application.Tags
	client *http.Client
}

// NewWorkerWorkflowHosts 使用 albums/tags 的真实权限及事件链；client=nil 时保持 fetch 的无默认超时策略。
func NewWorkerWorkflowHosts(albums *application.Albums, tags *application.Tags, client *http.Client) *WorkerWorkflowHosts {
	if client == nil {
		client = &http.Client{}
	}
	return &WorkerWorkflowHosts{albums: albums, tags: tags, client: client}
}

// CallWorkerWorkflowHost 为 owner 执行原六个方法，args 继续保留数组调用形态和既有 DTO 映射。
func (s *WorkerWorkflowHosts) CallWorkerWorkflowHost(ctx context.Context, owner, name string, args json.RawMessage, hosts []string) (json.RawMessage, error) {
	var values []json.RawMessage
	if err := json.Unmarshal(args, &values); err != nil {
		return nil, err
	}
	actor := domain.Actor{User: domain.User{ID: owner}}
	var result any
	var err error
	get := func(index int, out any) error {
		if index >= len(values) {
			return errors.New("missing host function argument")
		}
		return json.Unmarshal(values[index], out)
	}
	switch name {
	case "searchAlbums":
		var q struct {
			ID      *string `json:"id"`
			Name    *string `json:"name"`
			AssetID *string `json:"assetId"`
			Owned   *bool   `json:"isOwned"`
			Shared  *bool   `json:"isShared"`
		}
		if err = get(0, &q); err != nil {
			break
		}
		var rows []domain.AlbumView
		rows, err = s.albums.List(ctx, actor, domain.AlbumQuery{ID: q.ID, Name: q.Name, AssetID: q.AssetID, Owned: q.Owned, Shared: q.Shared})
		if err == nil {
			out := make([]albumResponse, 0, len(rows))
			for _, row := range rows {
				out = append(out, albumDTO(row))
			}
			result = out
		}
	case "createAlbum":
		var q struct {
			Name        string            `json:"albumName"`
			Description *string           `json:"description"`
			Assets      []string          `json:"assetIds"`
			Users       []albumMemberBody `json:"albumUsers"`
		}
		if err = get(0, &q); err != nil {
			break
		}
		input := domain.AlbumCreate{Name: q.Name, Description: q.Description, AssetIDs: q.Assets}
		for _, m := range q.Users {
			role := ""
			if m.Role != nil {
				role = *m.Role
			}
			input.Members = append(input.Members, domain.AlbumMembership{UserID: m.UserID, Role: role})
		}
		var row domain.AlbumView
		row, err = s.albums.Create(ctx, actor, input)
		if err == nil {
			result = albumDTO(row)
		}
	case "addAssetsToAlbum":
		var id string
		var dto struct {
			IDs []string `json:"ids"`
		}
		if err = get(0, &id); err != nil {
			break
		}
		if err = get(1, &dto); err != nil {
			break
		}
		result, err = s.albums.Assets(ctx, actor, id, dto.IDs, false)
	case "addAssetsToAlbums":
		var q struct {
			Albums []string `json:"albumIds"`
			Assets []string `json:"assetIds"`
		}
		if err = get(0, &q); err != nil {
			break
		}
		var success bool
		var reason string
		success, reason, err = s.albums.AddToAlbums(ctx, actor, q.Albums, q.Assets)
		result = struct {
			Success bool   `json:"success"`
			Error   string `json:"error,omitempty"`
		}{success, reason}
	case "bulkTagAssets":
		var q struct {
			Tags   []string `json:"tagIds"`
			Assets []string `json:"assetIds"`
		}
		if err = get(0, &q); err != nil {
			break
		}
		var count int
		count, err = s.tags.BulkAssets(ctx, actor, q.Tags, q.Assets)
		result = map[string]int{"count": count}
	case "httpRequest":
		return s.request(ctx, values, hosts)
	default:
		return nil, errors.New("unknown workflow host function")
	}
	if err != nil {
		return nil, workerWorkflowHostFault(err)
	}
	return json.Marshal(result)
}

// workerWorkflowHostFault 把现有业务错误还原成 Nest HttpException response 结构，普通异常仍交运行器包装 500。
func workerWorkflowHostFault(err error) error {
	var fault *domain.Fault
	if !errors.As(err, &fault) {
		return err
	}
	status := http.StatusInternalServerError
	switch fault.Kind {
	case domain.Invalid:
		status = 400
	case domain.Unauthenticated:
		status = 401
	case domain.Forbidden:
		status = 403
	case domain.Missing:
		status = 404
	case domain.Conflict:
		status = 409
	}
	return &ports.WorkerWorkflowHostError{Status: status, Message: map[string]any{"message": fault.Message, "error": http.StatusText(status), "statusCode": status}}
}

// workerWorkflowHostAllowed 精确沿原大小写无关的通配模式，* 可跨域名段，不扩大空名单权限。
func workerWorkflowHostAllowed(host string, patterns []string) bool {
	for _, p := range patterns {
		parts := strings.Split(strings.ToLower(p), "*")
		for i := range parts {
			parts[i] = regexp.QuoteMeta(parts[i])
		}
		if matched, _ := regexp.MatchString("^"+strings.Join(parts, ".*")+"$", strings.ToLower(host)); matched {
			return true
		}
	}
	return false
}

// request 先验证初始 URL 主机再使用标准重定向；沿原 fetch 不把 HTTP 非 2xx 转成宿主异常。
func (s *WorkerWorkflowHosts) request(ctx context.Context, values []json.RawMessage, hosts []string) (json.RawMessage, error) {
	if len(values) == 0 {
		return nil, errors.New("missing host function argument")
	}
	var address string
	if err := json.Unmarshal(values[0], &address); err != nil {
		return nil, err
	}
	parsed, err := url.Parse(address)
	if err != nil || parsed.Host == "" {
		return nil, errors.New("Invalid URL")
	}
	if !workerWorkflowHostAllowed(parsed.Hostname(), hosts) {
		return nil, errors.New("Hostname did not match any listed in methods[].allowedHosts in the plugin manifest")
	}
	var options struct {
		Method  string            `json:"method"`
		Headers map[string]string `json:"headers"`
		Body    *string           `json:"body"`
	}
	if len(values) > 1 {
		if err = json.Unmarshal(values[1], &options); err != nil {
			return nil, err
		}
	}
	if options.Method == "" {
		options.Method = "GET"
	}
	if (options.Method == "GET" || options.Method == "HEAD") && options.Body != nil {
		return nil, errors.New("Request with GET/HEAD method cannot have body")
	}
	var body io.Reader
	if options.Body != nil {
		body = strings.NewReader(*options.Body)
	}
	request, err := http.NewRequestWithContext(ctx, options.Method, address, body)
	if err != nil {
		return nil, err
	}
	for k, v := range options.Headers {
		request.Header.Set(k, v)
	}
	// fetch 对字符串正文自动补 text/plain；显式请求头（包括空值）仍由插件决定。
	contentTypeSet := false
	for k := range options.Headers {
		if strings.EqualFold(k, "Content-Type") {
			contentTypeSet = true
			break
		}
	}
	if options.Body != nil && !contentTypeSet {
		request.Header.Set("Content-Type", "text/plain;charset=UTF-8")
	}
	response, err := s.client.Do(request)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	bytes, err := io.ReadAll(response.Body)
	if err != nil {
		return nil, err
	}
	return json.Marshal(map[string]any{"ok": response.StatusCode >= 200 && response.StatusCode < 300, "status": response.StatusCode, "body": strings.ToValidUTF8(string(bytes), "�")})
}
