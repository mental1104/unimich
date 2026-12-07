package application

import (
	"context"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"github.com/mental1104/immich/server/go-api/internal/ports"
	"sync"
)

// FutoConfiguration 保存原进程级带宽状态，连接数和仓库每次从原数据库读取。
type FutoConfiguration struct {
	store         ports.FutoConfigStore
	resolver      ports.FutoConnectionResolver
	mu            sync.RWMutex
	bandwidth     domain.FutoBandwidth
	bandwidthSink func(domain.FutoBandwidth)
}

// SetBandwidthSink 在装配时注入原生代理配置接收方并立即重放启动值；回调不得重新进入本配置服务。
func (s *FutoConfiguration) SetBandwidthSink(sink func(domain.FutoBandwidth)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.bandwidthSink = sink
	if sink != nil {
		sink(s.bandwidth)
	}
}

// NewFutoConfiguration 注入原配置 store/resolver，保持原模块 bootstrap 前的默认不限速状态。
func NewFutoConfiguration(store ports.FutoConfigStore, resolver ports.FutoConnectionResolver) *FutoConfiguration {
	return &FutoConfiguration{store: store, resolver: resolver}
}

// Bootstrap 在 ctx 下恢复原进程带宽，仅在 FUTO 状态初始化成功后调用。
// 失败由装配层记录为 FUTO 问题，不阻断与备份无关的主 API；不假称配置读取成功。
func (s *FutoConfiguration) Bootstrap(ctx context.Context) error {
	value, e := s.store.FutoBandwidth(ctx)
	if e != nil {
		return e
	}
	if value != nil {
		s.mu.Lock()
		s.bandwidth = *value
		if s.bandwidthSink != nil {
			s.bandwidthSink(s.bandwidth)
		}
		s.mu.Unlock()
	}
	return nil
}

// placementKey 保留原 `${siteCode}/${storageClusterCode}` 的去重键，包括 null 的字面形式。
func placementKey(p domain.FutoPlacement) string {
	site, cluster := "null", "null"
	if p.SiteCode != nil {
		site = *p.SiteCode
	}
	if p.StorageClusterCode != nil {
		cluster = *p.StorageClusterCode
	}
	return site + "/" + cluster
}

// Get 在 ctx 下解析真实仓库放置，override 优先但不跳过自动值解析；空仓库仍返回全局放置。
func (s *FutoConfiguration) Get(ctx context.Context) (domain.FutoConfig, error) {
	s.mu.RLock()
	bandwidth := s.bandwidth
	s.mu.RUnlock()
	override, e := s.store.FutoConnectionsOverride(ctx)
	if e != nil {
		return domain.FutoConfig{}, e
	}
	placements, e := s.store.FutoPlacements(ctx)
	if e != nil {
		return domain.FutoConfig{}, e
	}
	if len(placements) == 0 {
		placements = []domain.FutoPlacement{{}}
	}
	result := domain.FutoConfig{Bandwidth: bandwidth, Connections: domain.FutoConnections{Override: override, Min: 1, Max: 128, Placements: []domain.FutoConnectionPlacement{}}}
	seen := map[string]bool{}
	for _, p := range placements {
		key := placementKey(p)
		if seen[key] {
			continue
		}
		seen[key] = true
		automatic, source := s.resolver.Resolve(ctx, p)
		effective := automatic
		if override != nil {
			effective = float64(*override)
			source = "override"
		}
		result.Connections.Placements = append(result.Connections.Placements, domain.FutoConnectionPlacement{FutoPlacement: p, Automatic: automatic, Effective: effective, Source: source})
	}
	return result, nil
}

// Update 在 ctx 下按原顺序先保存带宽并更新进程状态，再修改连接数；后一步失败不回滚前一步。
func (s *FutoConfiguration) Update(ctx context.Context, update domain.FutoConfigUpdate) (domain.FutoConfig, error) {
	if update.Bandwidth != nil {
		if e := s.store.SetFutoBandwidth(ctx, *update.Bandwidth); e != nil {
			return domain.FutoConfig{}, e
		}
		s.mu.Lock()
		s.bandwidth = *update.Bandwidth
		if s.bandwidthSink != nil {
			s.bandwidthSink(s.bandwidth)
		}
		s.mu.Unlock()
	}
	if update.ConnectionsPresent {
		if e := s.store.SetFutoConnectionsOverride(ctx, update.Connections); e != nil {
			return domain.FutoConfig{}, e
		}
	}
	return s.Get(ctx)
}
