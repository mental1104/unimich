package application

import (
	"context"
	"encoding/json"
	"errors"
	"sync"

	"github.com/mental1104/immich/server/go-api/internal/domain"
	"github.com/mental1104/immich/server/go-api/internal/ports"
)

// FutoBackends 编排真实后端创建/查询、提供方在线检查以及原遥测/通知副作用。
type FutoBackends struct {
	store    ports.FutoBackendStore
	provider ports.FutoBackendProvider
	events   ports.FutoBackendEvents
}

// NewFutoBackends 注入原表存储、真实提供方和独立 FUTO 事件端口，不提供虚假空列表。
func NewFutoBackends(store ports.FutoBackendStore, provider ports.FutoBackendProvider, events ports.FutoBackendEvents) *FutoBackends {
	return &FutoBackends{store: store, provider: provider, events: events}
}

// List 在 ctx 下按原顺序返回后端，同时并行执行云探测；本地/S3 的原 checkOnline 是空方法。
func (s *FutoBackends) List(ctx context.Context) ([]domain.FutoBackend, error) {
	rows, e := s.store.FutoBackends(ctx)
	if e != nil {
		return nil, e
	}
	out := make([]domain.FutoBackend, len(rows))
	configs := make([]domain.FutoBackendConfiguration, len(rows))
	// 原未知类型会在 checkOnline 调用处使整个列表返回 500；这里先校验类型，不能静默过滤坏行。
	for i, row := range rows {
		config := &configs[i]
		if e = json.Unmarshal(row.Configuration, config); e != nil {
			return nil, e
		}
		dto := domain.FutoBackend{ID: row.ID, Type: config.Type, IsOnline: true}
		switch config.Type {
		case "local":
			dto.Description = config.Path
		case "s3":
			dto.Description = config.Endpoint
		case "yucca":
			if domain.JSONTruthy(config.URL) {
				dto.Description = config.URL
			} else {
				dto.Description = json.RawMessage(`"FUTO Backups"`)
			}
		default:
			return nil, errors.New("unsupported stored backup backend")
		}
		out[i] = dto
	}
	var waiting sync.WaitGroup
	for i, config := range configs {
		if config.Type != "yucca" {
			continue
		}
		waiting.Add(1)
		go func(index int, configuration domain.FutoBackendConfiguration) {
			defer waiting.Done()
			failure := s.provider.Online(ctx, configuration)
			if failure != nil {
				out[index].IsOnline = false
				out[index].Error = failure
			}
		}(i, config)
	}
	waiting.Wait()
	return out, nil
}

// CreateLocal 在 ctx 下先提交原 path，再按原顺序触发异步遥测与 BackendCreate；不创建目录或仓库。
func (s *FutoBackends) CreateLocal(ctx context.Context, path string) (domain.FutoBackend, error) {
	row, e := s.store.CreateFutoLocalBackend(ctx, path)
	if e != nil {
		return domain.FutoBackend{}, e
	}
	description, _ := json.Marshal(path)
	dto := domain.FutoBackend{Type: "local", ID: row.ID, Description: description, IsOnline: true}
	s.provider.CreatedBackend(row.ID)
	_ = s.events.BackendCreated(ctx, dto)
	return dto, nil
}
