package application

import (
	"bytes"
	"context"
	"crypto/hkdf"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"github.com/mental1104/immich/server/go-api/internal/ports"
	"reflect"
)

// FutoRepositories 编排原本地登记、真实后端与加密初始化；保留原非原子失败边界。
type FutoRepositories struct {
	parent       context.Context
	store        ports.FutoRepositoryStore
	backend      ports.FutoRepositoryBackend
	restic       ports.FutoResticInitialization
	events       ports.FutoRepositoryEvents
	cancelAll    func(context.Context, string) error
	fallbackName string
}

// NewFutoRepositories 注入依赖和进程 parent，不创建目录、迁移或初始化任何仓库。
// 已受理操作与原版一样不因 HTTP 断开而取消，但 parent 关闭会终止剩余操作。
func NewFutoRepositories(parent context.Context, store ports.FutoRepositoryStore, backend ports.FutoRepositoryBackend, restic ports.FutoResticInitialization, events ports.FutoRepositoryEvents) *FutoRepositories {
	return &FutoRepositories{parent: parent, store: store, backend: backend, restic: restic, events: events}
}

// operationContext 保留 request 的追踪值，取消来源改为进程生命周期；调用者必须执行返回的 release。
// release 注销 parent 回调并释放上下文，避免每次完成后留下取消监听或 goroutine。
func (s *FutoRepositories) operationContext(request context.Context) (context.Context, func()) {
	ctx, cancel := context.WithCancel(context.WithoutCancel(request))
	stop := context.AfterFunc(s.parent, cancel)
	if s.parent.Err() != nil {
		cancel()
	}
	return ctx, func() { stop(); cancel() }
}

// repositoryBackendConfig 保留原配置对象；未知类型的工厂结果在仓库列举中失败后被该后端的 catch 忽略。
// null 原配置在工厂访问 type 时已失败，必须在列举 catch 之前传播。
func repositoryBackendConfig(raw json.RawMessage) (domain.FutoBackendConfiguration, error) {
	var config domain.FutoBackendConfiguration
	if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return config, errors.New("stored backup configuration is null")
	}
	if e := json.Unmarshal(raw, &config); e != nil {
		return config, e
	}
	return config, nil
}

// backendByID 在 ctx 下按原 UUID 条件查询后端，合法但缺失的身份返回原 404 文案。
func (s *FutoRepositories) backendByID(ctx context.Context, id string) (domain.FutoBackendConfiguration, error) {
	row, e := s.store.FutoBackend(ctx, id)
	if e != nil {
		return domain.FutoBackendConfiguration{}, e
	}
	if row == nil {
		return domain.FutoBackendConfiguration{}, fault(domain.Missing, "Backend not found locally")
	}
	return repositoryBackendConfig(row.Configuration)
}

// repositoryConfiguration 编码路径与保留策略，SQL NULL 仍明确输出 null。
func repositoryConfiguration(paths []string, policy json.RawMessage) json.RawMessage {
	value, _ := domain.FutoJSON(struct {
		Paths  []string        `json:"paths"`
		Policy json.RawMessage `json:"retentionPolicy"`
	}{paths, policy})
	return value
}

// repositoryBackends 只公开后端身份/类型和本次实际可用状态，不包含保存的端点或凭据。
func repositoryBackends(id, kind string, online, create bool) json.RawMessage {
	var primary json.RawMessage
	if create {
		primary, _ = domain.FutoJSON(struct {
			ID     string `json:"id"`
			Online bool   `json:"online"`
			Type   string `json:"type"`
		}{id, online, kind})
	} else {
		primary, _ = domain.FutoJSON(struct {
			ID     string `json:"id"`
			Type   string `json:"type"`
			Online bool   `json:"online"`
		}{id, kind, online})
	}
	group, _ := domain.FutoJSON(struct {
		Primary   json.RawMessage `json:"primary"`
		Secondary []any           `json:"secondary"`
	}{primary, []any{}})
	value, _ := domain.FutoJSON(struct {
		Backends json.RawMessage `json:"backends"`
	}{group})
	return value
}

// repositoryPublic 按原 create/list/update 展开顺序合并字段，保证 JSON 事件名的键顺序兼容。
func repositoryPublic(remote domain.FutoRemoteRepository, row domain.FutoRepositoryRecord, paths []string, metric json.RawMessage, kind string, online, create bool) (json.RawMessage, error) {
	if metric == nil {
		metric = json.RawMessage(`{"sizeBytes":0}`)
	}
	local, _ := domain.FutoJSON(struct {
		Metrics       json.RawMessage `json:"metrics"`
		Configuration json.RawMessage `json:"configuration"`
	}{metric, repositoryConfiguration(paths, row.RetentionPolicy)})
	id, _ := domain.FutoJSON(struct {
		ID string `json:"id"`
	}{row.ID})
	backends := repositoryBackends(row.BackendID, kind, online, create)
	if create {
		return domain.MergeFutoJSON(local, remote.Wire, id, backends)
	}
	return domain.MergeFutoJSON(remote.Wire, id, local, backends)
}

// derivedPassword 在 ctx 下按原 HKDF-SHA256、32 字节零 salt 和远端 ID 派生密码；不改安装密钥。
// Buffer.from(hex) 的无效尾部/奇数字符截断和空字符串语义保留，不生成或替换安装身份。
func (s *FutoRepositories) derivedPassword(ctx context.Context, remoteID string) (string, error) {
	text, e := s.store.FutoMasterKey(ctx)
	if e != nil {
		return "", e
	}
	return futoEncryptionPassword(text, remoteID)
}

// futoEncryptionPassword 对已读取的原字符串 masterHex 执行原 hex/HKDF；remoteID 必须使用远端身份。
// 冻结 Node WebCrypto 接受空字节输入，不能额外拒绝历史空值而改变其可解密密码。
func futoEncryptionPassword(text, remoteID string) (string, error) {
	end := 0
	for end+1 < len(text) {
		if _, e := hex.DecodeString(text[end : end+2]); e != nil {
			break
		}
		end += 2
	}
	key, e := hex.DecodeString(text[:end])
	if e != nil {
		return "", errors.New("backup master key is invalid")
	}
	derived, e := hkdf.Key(sha256.New, key, make([]byte, 32), "repository-"+remoteID, 32)
	if e != nil {
		return "", e
	}
	return hex.EncodeToString(derived), nil
}

// localProjection 在 ctx 下加载真实本地配置和统计，未登记不能伪造空配置。
func (s *FutoRepositories) localProjection(ctx context.Context, id string) (domain.FutoRepositoryRecord, []string, json.RawMessage, error) {
	row, e := s.store.FutoRepository(ctx, id)
	if e != nil {
		return domain.FutoRepositoryRecord{}, nil, nil, e
	}
	if row == nil {
		return domain.FutoRepositoryRecord{}, nil, nil, fault(domain.Missing, "Repository not found locally")
	}
	paths, e := s.store.FutoLocalRepositoryPaths(ctx, id)
	if e != nil {
		return *row, nil, nil, e
	}
	metric, e := s.store.FutoLocalRepositoryMetric(ctx, id)
	if e != nil {
		return *row, nil, nil, e
	}
	return *row, paths, metric, nil
}

// Create 在 ctx 下按原顺序创建真实远端、初始化 Restic、写本地行和路径，再发送通知/可选遥测。
// 任一步失败均保留原版已产生的目录/记录，不能谎称跨文件与数据库的原子回滚。
func (s *FutoRepositories) Create(ctx context.Context, backendID string, dto domain.FutoRepositoryUpdate) (json.RawMessage, error) {
	ctx, release := s.operationContext(ctx)
	defer release()
	if backendID == "" {
		rows, e := s.store.FutoBackends(ctx)
		if e != nil {
			return nil, e
		}
		for _, row := range rows {
			if _, e := repositoryBackendConfig(row.Configuration); e != nil {
				return nil, e
			}
		}
		if len(rows) == 0 {
			return nil, errors.New("no backup backend configured")
		}
		backendID = rows[0].ID
	}
	config, e := s.backendByID(ctx, backendID)
	if e != nil {
		return nil, e
	}
	remote, e := s.backend.CreateRepository(ctx, config, dto)
	if e != nil {
		return nil, e
	}
	id := domain.NewFutoUUID()
	endpoint, e := s.backend.RepositoryEndpoint(ctx, config, remote.ID)
	if e != nil {
		return nil, e
	}
	password, e := s.derivedPassword(ctx, remote.ID)
	if e != nil {
		return nil, e
	}
	if e = s.restic.Init(ctx, endpoint, password, remote.FutoPlacement); e != nil {
		return nil, e
	}
	policy := dto.RetentionPolicy
	if len(policy) == 0 {
		policy = json.RawMessage(`{"keepWithin":"60d"}`)
	}
	row := domain.FutoRepositoryRecord{ID: id, RemoteID: remote.ID, BackendID: backendID, Name: remote.Name, RetentionPolicy: policy, FutoPlacement: remote.FutoPlacement}
	if e = s.store.CreateFutoRepository(ctx, row); e != nil {
		return nil, e
	}
	paths := []string{}
	if dto.Paths != nil {
		paths = *dto.Paths
	}
	for _, path := range paths {
		if e = s.store.AddFutoRepositoryPath(ctx, id, path); e != nil {
			return nil, e
		}
	}
	metric, e := s.store.FutoLocalRepositoryMetric(ctx, id)
	if e != nil {
		return nil, e
	}
	public, e := repositoryPublic(remote, row, paths, metric, config.Type, true, true)
	if e != nil {
		return nil, e
	}
	s.backend.RepositoryTelemetry("Created repository", map[string]any{"repositoryId": remote.ID, "backendId": backendID})
	_ = s.events.RepositoryEvent(ctx, "RepositoryCreate", id, public)
	return public, nil
}

// List 在 ctx 下合并真实远端、本地配置和统计；远端失败只让该后端记录离线，不删除登记。
func (s *FutoRepositories) List(ctx context.Context) ([]json.RawMessage, error) {
	ctx, release := s.operationContext(ctx)
	defer release()
	backends, e := s.store.FutoBackends(ctx)
	if e != nil {
		return nil, e
	}
	configs := map[string]domain.FutoBackendConfiguration{}
	remotes := map[string][]domain.FutoRemoteRepository{}
	for _, row := range backends {
		config, e := repositoryBackendConfig(row.Configuration)
		if e != nil {
			return nil, e
		}
		configs[row.ID] = config
	}
	for _, row := range backends {
		values, e := s.backend.ListRepositories(ctx, configs[row.ID])
		if e == nil {
			remotes[row.ID] = values
		}
	}
	rows, e := s.store.FutoRepositories(ctx)
	if e != nil {
		return nil, e
	}
	allPaths, e := s.store.FutoRepositoryPaths(ctx)
	if e != nil {
		return nil, e
	}
	allMetrics, e := s.store.FutoRepositoryMetrics(ctx)
	if e != nil {
		return nil, e
	}
	metrics := map[string]json.RawMessage{}
	for _, m := range allMetrics {
		metrics[m.RepositoryID] = m.Value
	}
	out := []json.RawMessage{}
	for _, row := range rows {
		paths := []string{}
		for _, p := range allPaths {
			if p.RepositoryID == row.ID {
				paths = append(paths, p.Path)
			}
		}
		remote := domain.FutoRemoteRepository{}
		online := false
		for i, value := range remotes[row.BackendID] {
			if value.ID == row.RemoteID {
				remote = value
				online = true
				remotes[row.BackendID] = append(remotes[row.BackendID][:i], remotes[row.BackendID][i+1:]...)
				break
			}
		}
		if online {
			if !reflect.DeepEqual(remote.Name, row.Name) || !reflect.DeepEqual(remote.FutoPlacement, row.FutoPlacement) {
				row.Name = remote.Name
				row.FutoPlacement = remote.FutoPlacement
				if e := s.store.UpdateFutoRepositoryName(ctx, row, nil); e != nil {
					return nil, e
				}
			}
		} else {
			name := "Unknown"
			if row.Name != nil {
				name = *row.Name
			}
			remote.Wire, _ = domain.FutoJSON(struct {
				ID   string `json:"id"`
				Name string `json:"name"`
				Worm bool   `json:"worm"`
				domain.FutoPlacement
			}{row.ID, name, false, row.FutoPlacement})
		}
		config, exists := configs[row.BackendID]
		if !exists {
			return nil, errors.New("backup backend is missing")
		}
		public, e := repositoryPublic(remote, row, paths, metrics[row.ID], config.Type, online, false)
		if e != nil {
			return nil, e
		}
		out = append(out, public)
	}
	for _, backend := range backends {
		for _, remote := range remotes[backend.ID] {
			public, e := domain.MergeFutoJSON(remote.Wire, repositoryBackends(backend.ID, configs[backend.ID].Type, true, false))
			if e != nil {
				return nil, e
			}
			out = append(out, public)
		}
	}
	return out, nil
}

// Update 在 ctx 下保留原空名称条件、路径集合差分和远端先写的失败边界，不修改原片。
func (s *FutoRepositories) Update(ctx context.Context, id, backendID string, dto domain.FutoRepositoryUpdate) (json.RawMessage, error) {
	ctx, release := s.operationContext(ctx)
	defer release()
	remoteID := id
	if backendID == "" {
		row, e := s.store.FutoRepository(ctx, id)
		if e != nil {
			return nil, e
		}
		if row == nil {
			return nil, fault(domain.Missing, "Repository not found locally")
		}
		backendID = row.BackendID
		remoteID = row.RemoteID
	}
	config, e := s.backendByID(ctx, backendID)
	if e != nil {
		return nil, e
	}
	var remote domain.FutoRemoteRepository
	if dto.Name != nil && *dto.Name != "" || dto.Worm != nil {
		remote, e = s.backend.UpdateRepository(ctx, config, remoteID, dto)
	} else {
		remote, e = s.backend.ReadRepository(ctx, config, remoteID)
	}
	if e != nil {
		return nil, e
	}
	if dto.Paths != nil {
		current, e := s.store.FutoRepositoryPaths(ctx)
		if e != nil {
			return nil, e
		}
		requested := map[string]bool{}
		existing := map[string]bool{}
		for _, p := range *dto.Paths {
			requested[p] = true
		}
		for _, p := range current {
			if p.RepositoryID != id {
				continue
			}
			existing[p.Path] = true
			if !requested[p.Path] {
				if e = s.store.DeleteFutoRepositoryPath(ctx, id, p.Path); e != nil {
					return nil, e
				}
			}
		}
		for _, path := range *dto.Paths {
			if !existing[path] {
				if e = s.store.AddFutoRepositoryPath(ctx, id, path); e != nil {
					return nil, e
				}
				existing[path] = true
			}
		}
	}
	row, e := s.store.FutoRepository(ctx, id)
	if e != nil {
		return nil, e
	}
	if row == nil {
		row = &domain.FutoRepositoryRecord{ID: id}
	}
	row.Name = remote.Name
	if e = s.store.UpdateFutoRepositoryName(ctx, *row, dto.RetentionPolicy); e != nil {
		return nil, e
	}
	record, paths, metric, e := s.localProjection(ctx, id)
	if e != nil {
		return nil, e
	}
	record.BackendID = backendID
	public, e := repositoryPublic(remote, record, paths, metric, config.Type, true, false)
	if e != nil {
		return nil, e
	}
	s.backend.RepositoryTelemetry("Updated repository", map[string]any{"repositoryId": id})
	_ = s.events.RepositoryEvent(ctx, "RepositoryUpdate", id, public)
	return public, nil
}
