package application

import (
	"context"
	"errors"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"github.com/mental1104/immich/server/go-api/internal/ports"
)

// Geodata 编排原地名与标记查询；不自行导入资源、不调用外部地图、不改变共享资源权限。
type Geodata struct {
	store     ports.GeodataStore
	countries ports.CountryNames
}

// NewGeodata 注入原地理存储与国家资源适配器，生命周期归装配层；返回无启动副作用的用例。
func NewGeodata(store ports.GeodataStore, countries ports.CountryNames) *Geodata {
	return &Geodata{store: store, countries: countries}
}

// Names 在 ctx 下返回当前 worker 导入的中文目录，不缓存数据库结果。
func (s *Geodata) Names(ctx context.Context) ([]domain.GeodataName, error) {
	return s.store.LocalizedGeodataNames(ctx)
}

// Places 使用 ctx/name 分别查询原文和可选中文别名；localized 为真时按原中文优先、ID 去重、总数二十合并。
func (s *Geodata) Places(ctx context.Context, name string, localized bool) ([]domain.GeodataPlace, error) {
	original, e := s.store.SearchGeodataPlaces(ctx, name)
	if e != nil {
		return nil, e
	}
	if !localized {
		return original, nil
	}
	local, e := s.store.SearchLocalizedGeodata(ctx, name)
	if e != nil {
		return nil, e
	}
	result := make([]domain.GeodataPlace, 0, 20)
	seen := map[int32]bool{}
	for _, row := range append(local, original...) {
		if seen[row.ID] {
			continue
		}
		seen[row.ID] = true
		result = append(result, row)
		if len(result) == 20 {
			break
		}
	}
	return result, nil
}

// Markers 在 ctx 下按 actor 本人和原两个显式共享开关查询；管理员不隐式扩展全库权限。
func (s *Geodata) Markers(ctx context.Context, actor domain.Actor, query domain.MapQuery) ([]domain.MapMarker, error) {
	return s.store.MapGeodataMarkers(ctx, actor.User.ID, query)
}

// Reverse 在 ctx 下先加载原国家资源，再以 latitude/longitude 查最近城市，未命中才查国家多边形。
// 即使海洋无匹配，原服务仍返回一个全 null 定位；基础设施错误直接返回，不能冒充空匹配。
func (s *Geodata) Reverse(ctx context.Context, latitude, longitude float64) ([]domain.GeodataLocation, error) {
	_, e := s.countries.CountryName(ctx, "", false)
	if e != nil {
		return nil, e
	}
	city, e := s.store.ReverseGeodataCity(ctx, latitude, longitude)
	location := domain.GeodataLocation{}
	if e == nil {
		country, e := s.countries.CountryName(ctx, city.Code, false)
		if e != nil {
			return nil, e
		}
		location = domain.GeodataLocation{City: &city.Name, State: city.State, Country: country}
	} else if errors.Is(e, ports.ErrNotFound) {
		code, e := s.store.ReverseGeodataCountry(ctx, latitude, longitude)
		if e == nil {
			location.Country, e = s.countries.CountryName(ctx, code, true)
			if e != nil {
				return nil, e
			}
		} else if !errors.Is(e, ports.ErrNotFound) {
			return nil, e
		}
	} else {
		return nil, e
	}
	return []domain.GeodataLocation{location}, nil
}
