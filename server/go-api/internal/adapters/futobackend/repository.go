package futobackend

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

// localRepositoryPath 保留 Node resolve/dirname 约束；只允许根目录的直接子目录，不跟随额外规范化。
func localRepositoryPath(config domain.FutoBackendConfiguration, id string) (string, error) {
	var path any
	if json.Unmarshal(config.Path, &path) != nil {
		return "", errors.New("backup root path is invalid")
	}
	text, ok := path.(string)
	if !ok {
		return "", errors.New("backup root path is invalid")
	}
	root, e := filepath.Abs(text)
	if e != nil {
		return "", e
	}
	child := filepath.Join(root, id)
	if filepath.IsAbs(id) {
		child = filepath.Clean(id)
	}
	if filepath.Dir(child) != root {
		return "", errors.New("invalid backup repository id")
	}
	return child, nil
}

// localRoot 与 Node resolve(path) 一致，缺失/null/非字符串配置拒绝，不误用当前工作目录。
func localRoot(config domain.FutoBackendConfiguration) (string, error) {
	var value any
	if json.Unmarshal(config.Path, &value) != nil {
		return "", errors.New("backup root path is invalid")
	}
	text, ok := value.(string)
	if !ok {
		return "", errors.New("backup root path is invalid")
	}
	return filepath.Abs(text)
}

// readLocalMetadata 保留原读失败/非对象回退空对象；只在投影时检查 name 类型。
func readLocalMetadata(directory string) json.RawMessage {
	raw, e := os.ReadFile(filepath.Join(directory, "futo-backups.json"))
	if e != nil {
		return json.RawMessage(`{}`)
	}
	var value map[string]json.RawMessage
	if json.Unmarshal(raw, &value) != nil || value == nil {
		return json.RawMessage(`{}`)
	}
	return raw
}

// localName 读取原有效字符串名称，缺失/null/损坏值使用 Unknown，空字符串保留。
func localName(directory string) string {
	var value map[string]json.RawMessage
	_ = json.Unmarshal(readLocalMetadata(directory), &value)
	var name any
	if json.Unmarshal(value["name"], &name) != nil {
		return "Unknown"
	}
	if text, ok := name.(string); ok {
		return text
	}
	return "Unknown"
}

// writeLocalName 先保留未知元信息，再以 wx 临时文件+rename 原子替换；失败清理仅本轮临时文件。
func writeLocalName(directory, name string) error {
	patch, e := domain.FutoJSON(struct {
		Name string `json:"name"`
	}{name})
	if e != nil {
		return e
	}
	content, e := domain.MergeFutoJSON(readLocalMetadata(directory), patch)
	if e != nil {
		return e
	}
	path := filepath.Join(directory, "futo-backups.json")
	temporary := path + "." + domain.NewFutoUUID() + ".tmp"
	file, e := os.OpenFile(temporary, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0666)
	if e != nil {
		return e
	}
	defer os.Remove(temporary)
	_, e = file.Write(content)
	closeErr := file.Close()
	if e != nil {
		return e
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(temporary, path)
}

// localRemote 投影原 local 后端字段顺序；worm 只反映当前请求，原版本来不将其持久化。
func localRemote(id, name string, worm bool) (domain.FutoRemoteRepository, error) {
	raw, e := domain.FutoJSON(struct {
		ID             string  `json:"id"`
		Name           string  `json:"name"`
		Worm           bool    `json:"worm"`
		Site           *string `json:"siteCode"`
		Cluster        *string `json:"storageClusterCode"`
		ConnectionID   string  `json:"connectionId"`
		ConnectionType string  `json:"connectionType"`
		Metrics        struct {
			Size int `json:"sizeBytes"`
		} `json:"metrics"`
	}{ID: id, Name: name, Worm: worm, ConnectionType: "local"})
	return domain.FutoRemoteRepository{ID: id, Name: &name, Wire: raw}, e
}

// repositoryRequest 在 ctx 下执行真实云 SDK JSON 请求，原 200/201/202/204 成功规则不扩大为全部 2xx。
func (c *Client) repositoryRequest(ctx context.Context, config domain.FutoBackendConfiguration, method, path string, input any) (json.RawMessage, error) {
	var body []byte
	var e error
	if input != nil {
		body, e = domain.FutoJSON(input)
		if e != nil {
			return nil, e
		}
	}
	r, e := c.requestAccept(ctx, config, method, path, body, "application/json")
	if e != nil {
		return nil, e
	}
	defer r.Body.Close()
	raw, e := io.ReadAll(r.Body)
	if e != nil {
		return nil, e
	}
	switch r.StatusCode {
	case 200, 201, 202, 204:
	default:
		return nil, &domain.FutoProviderFailure{Status: r.StatusCode}
	}
	if !strings.Contains(r.Header.Get("Content-Type"), "json") {
		raw, _ = json.Marshal(string(raw))
	} else if len(raw) == 0 {
		raw = []byte("null")
	}
	if !json.Valid(raw) {
		return nil, errors.New("backup provider repository response is invalid")
	}
	return raw, nil
}

// remoteRepository 提取真实提供方 wrapper.repository，并保留原公开扩展字段的 JSON 顺序。
func remoteRepository(raw json.RawMessage) (domain.FutoRemoteRepository, error) {
	var wrapper struct {
		Repository json.RawMessage `json:"repository"`
	}
	if e := json.Unmarshal(raw, &wrapper); e != nil {
		return domain.FutoRemoteRepository{}, e
	}
	var v domain.FutoRemoteRepository
	if e := json.Unmarshal(wrapper.Repository, &v); e != nil {
		return v, e
	}
	v.Wire = wrapper.Repository
	return v, nil
}

// CreateRepository 在 ctx 下创建真实本地元信息或调用云提供方；原 S3 create 明确失败。
func (c *Client) CreateRepository(ctx context.Context, config domain.FutoBackendConfiguration, dto domain.FutoRepositoryUpdate) (domain.FutoRemoteRepository, error) {
	if e := ctx.Err(); e != nil {
		return domain.FutoRemoteRepository{}, e
	}
	switch config.Type {
	case "local":
		id := domain.NewFutoUUID()
		path, e := localRepositoryPath(config, id)
		if e != nil {
			return domain.FutoRemoteRepository{}, e
		}
		if e = os.MkdirAll(path, 0777); e != nil {
			return domain.FutoRemoteRepository{}, e
		}
		if dto.Name == nil {
			return domain.FutoRemoteRepository{}, errors.New("backup name is missing")
		}
		if e = writeLocalName(path, *dto.Name); e != nil {
			return domain.FutoRemoteRepository{}, e
		}
		return localRemote(id, *dto.Name, dto.Worm != nil && *dto.Worm)
	case "yucca":
		raw, e := c.repositoryRequest(ctx, config, "POST", "/api/repository", dto)
		if e != nil {
			return domain.FutoRemoteRepository{}, e
		}
		return remoteRepository(raw)
	default:
		return domain.FutoRemoteRepository{}, errors.New("backup backend method not implemented")
	}
}

// ReadRepository 在 ctx 下读取真实目录或云记录，local 无目录时失败，不猜测可用状态。
func (c *Client) ReadRepository(ctx context.Context, config domain.FutoBackendConfiguration, id string) (domain.FutoRemoteRepository, error) {
	if e := ctx.Err(); e != nil {
		return domain.FutoRemoteRepository{}, e
	}
	switch config.Type {
	case "local":
		path, e := localRepositoryPath(config, id)
		if e != nil {
			return domain.FutoRemoteRepository{}, e
		}
		stat, e := os.Stat(path)
		if e != nil {
			return domain.FutoRemoteRepository{}, e
		}
		if !stat.IsDir() {
			return domain.FutoRemoteRepository{}, errors.New("backup repository is not a directory")
		}
		return localRemote(id, localName(path), false)
	case "yucca":
		raw, e := c.repositoryRequest(ctx, config, "GET", "/api/repository/"+url.PathEscape(id), nil)
		if e != nil {
			return domain.FutoRemoteRepository{}, e
		}
		return remoteRepository(raw)
	default:
		return domain.FutoRemoteRepository{}, errors.New("backup backend method not implemented")
	}
}

// ListRepositories 保留原 local 缺失根目录→空结果；任一子目录 stat 失败使该后端整次列举失败。
func (c *Client) ListRepositories(ctx context.Context, config domain.FutoBackendConfiguration) ([]domain.FutoRemoteRepository, error) {
	if e := ctx.Err(); e != nil {
		return nil, e
	}
	switch config.Type {
	case "local":
		root, e := localRoot(config)
		if e != nil {
			return nil, e
		}
		files, e := os.ReadDir(root)
		if e != nil {
			return []domain.FutoRemoteRepository{}, nil
		}
		out := []domain.FutoRemoteRepository{}
		for _, entry := range files {
			path, e := localRepositoryPath(config, entry.Name())
			if e != nil {
				return nil, e
			}
			stat, e := os.Stat(path)
			if e != nil {
				return nil, e
			}
			if stat.IsDir() {
				r, e := localRemote(entry.Name(), localName(path), false)
				if e != nil {
					return nil, e
				}
				out = append(out, r)
			}
		}
		return out, nil
	case "yucca":
		raw, e := c.repositoryRequest(ctx, config, "GET", "/api/repository", nil)
		if e != nil {
			return nil, e
		}
		var wrapper struct {
			Repositories []json.RawMessage `json:"repositories"`
		}
		if e = json.Unmarshal(raw, &wrapper); e != nil {
			return nil, e
		}
		out := []domain.FutoRemoteRepository{}
		for _, raw := range wrapper.Repositories {
			var value domain.FutoRemoteRepository
			if e := json.Unmarshal(raw, &value); e != nil {
				return nil, e
			}
			value.Wire = raw
			out = append(out, value)
		}
		return out, nil
	default:
		return nil, errors.New("backup backend method not implemented")
	}
}

// UpdateRepository 保留 local name/worm 的原非持久 worm 行为；云端用原 PATCH 协议。
func (c *Client) UpdateRepository(ctx context.Context, config domain.FutoBackendConfiguration, id string, dto domain.FutoRepositoryUpdate) (domain.FutoRemoteRepository, error) {
	if e := ctx.Err(); e != nil {
		return domain.FutoRemoteRepository{}, e
	}
	switch config.Type {
	case "local":
		path, e := localRepositoryPath(config, id)
		if e != nil {
			return domain.FutoRemoteRepository{}, e
		}
		if dto.Name != nil {
			if e = writeLocalName(path, *dto.Name); e != nil {
				return domain.FutoRemoteRepository{}, e
			}
		}
		name := localName(path)
		if dto.Name != nil {
			name = *dto.Name
		}
		return localRemote(id, name, dto.Worm != nil && *dto.Worm)
	case "yucca":
		raw, e := c.repositoryRequest(ctx, config, "PATCH", "/api/repository/"+url.PathEscape(id), dto)
		if e != nil {
			return domain.FutoRemoteRepository{}, e
		}
		return remoteRepository(raw)
	default:
		return domain.FutoRemoteRepository{}, errors.New("backup backend method not implemented")
	}
}

// RepositoryEndpoint 保留原本地/S3 路径；云端优先共享原生代理，工具缺失或启动失败时获取原 direct URL。
func (c *Client) RepositoryEndpoint(ctx context.Context, config domain.FutoBackendConfiguration, id string) (string, error) {
	switch config.Type {
	case "local":
		return localRepositoryPath(config, id)
	case "s3":
		return "s3:" + tokenString(config.Endpoint) + "/" + id, nil
	case "yucca":
		var base string
		if len(config.URL) == 0 || string(config.URL) == "null" {
			var err error
			base, err = c.discovery.BaseURL(ctx)
			if err != nil {
				return "", err
			}
		} else if err := json.Unmarshal(config.URL, &base); err != nil {
			return "", err
		}
		// 保留原 `${baseUrl}/api` 拼接，包括已有根路径；不把认证 token 传给代理子进程。
		if endpoint, err := c.proxy.endpoint(ctx, base+"/api", id, tokenString(config.AccessToken)); err == nil {
			return endpoint, nil
		}
		raw, e := c.repositoryRequest(ctx, config, "POST", "/api/repository/"+url.PathEscape(id)+"/restic", nil)
		if e != nil {
			return "", e
		}
		var value struct {
			URL string `json:"url"`
		}
		e = json.Unmarshal(raw, &value)
		return value.URL, e
	default:
		return "", errors.New("unsupported stored backup backend")
	}
}
