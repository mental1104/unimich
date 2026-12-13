package domain

import "time"

// MapQuery 是经传输层校验的原标记筛选；归档 true 表示本人归档加时间轴，不是仅归档。
type MapQuery struct {
	Ratings                                  []int32
	Archived, WithPartners, WithSharedAlbums bool
	Favorite                                 *bool
	After, Before                            *time.Time
}

// GeodataName 是原 worker 导入的离线中文地名及别名，不内置或另建本地数据库。
type GeodataName struct {
	GeonameID     int32    `json:"geonameId"`
	Kind          string   `json:"kind"`
	Scope         string   `json:"scope"`
	Name          string   `json:"name"`
	Country       string   `json:"country"`
	State         *string  `json:"state"`
	LocalizedName string   `json:"localizedName"`
	Aliases       []string `json:"aliases"`
}

// GeodataPlace 保留原地点搜索投影；ID 仅用于中文/原文去重，行政区缺失字段省略。
type GeodataPlace struct {
	ID            int32   `json:"-"`
	Name          string  `json:"name"`
	Latitude      float64 `json:"latitude"`
	Longitude     float64 `json:"longitude"`
	Admin1Name    *string `json:"admin1name,omitempty"`
	Admin2Name    *string `json:"admin2name,omitempty"`
	Country       *string `json:"country,omitempty"`
	LocalizedName *string `json:"localizedName,omitempty"`
}

// GeodataLocation 是原逆编码结果；无任何匹配时仍返回一个三个 null 的对象。
type GeodataLocation struct {
	City    *string `json:"city"`
	State   *string `json:"state"`
	Country *string `json:"country"`
}

// GeodataCity 保存最近城市及原 alpha-2 国家代码，用公开资源映射国家名。
type GeodataCity struct {
	Code, Name string
	State      *string
}
