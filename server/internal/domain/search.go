package domain

import "time"

// SearchField 限定元数据搜索可用的字段；HTTP 层只从已知字段表构造，数据库层再次检查。
type SearchField string

// SearchTerm 是经过边界验证的单个旧版条件；字段决定使用 Text/Flag/Number/Date/Values/Bytes 中哪一项。
// Null 表示显式 JSON null，不能与未提供该条件混淆。
type SearchTerm struct {
	Field  SearchField
	Text   string
	Flag   bool
	Number int64
	Date   time.Time
	Values []string
	Bytes  []byte
	Null   bool
}

// AlbumBrowse 在已保存规则之上取交集，不改变规则本身。
type AlbumBrowse struct {
	Active      bool `json:",omitempty"`
	ShuffleSeed *uint32
	Order       string
	Ratings     []int32
	Media       string
	Favorites   bool
}

// Enabled 区分空的智能相簿浏览对象和未传浏览参数的普通搜索。
func (b AlbumBrowse) Enabled() bool { return b.Active || b.Order != "" }

// ShuffleCursor 仅指定已授权结果的顺序和上页终点，不携带访问范围。
type ShuffleCursor struct {
	Seed  uint32
	After string
}

// MetadataSearch 保存旧版搜索条件及分页选项；不会把 HTTP JSON 或 SQL 语句传入领域层。
type MetadataSearch struct {
	CacheAlbumCount                              bool `json:"-"`
	Shuffle                                      *ShuffleCursor
	Exclusions                                   *CollectionSearch
	Browse                                       AlbumBrowse
	Ratings                                      []int32
	Terms                                        []SearchTerm
	AlbumIDs                                     []string
	Size, Page                                   int64
	Ascending, WithDeleted, WithEXIF, WithPeople bool
	WithStacked                                  *bool
	Visibility                                   string
	// AlbumIDsAny/Seed 仅由目录文字搜索用例设置，外部请求不能指定任意查询范围。
	AlbumIDsAny []string
	Seed        string
}

// SearchPage 保存本页真实资产，HasNext 来自数据库多取一项；Total 不能冒充全库总数。
type SearchPage struct {
	ExploreStories  []ExploreStory
	ExploreThemes   map[string]ExploreTheme
	ExploreIDs      []string
	ExploreNext     string
	Suggestions     []PendingSuggestion
	AlbumDays       []PendingAlbumDay
	AlbumsTruncated bool
	ThemeCovers     map[string]string
	CoverIDs        map[string][]string
	Offset          int64
	Items           []AssetDetail
	HasNext         bool
}

// SearchOperator 是结构化协议允许的操作名；SQL 层必须以固定分支转换，不能直接拼入请求值。
type SearchOperator string

// SearchValueKind 限定结构化操作数的形状，避免在应用层继续传递 JSON 映射。
type SearchValueKind uint8

const (
	SearchText SearchValueKind = iota
	SearchNumber
	SearchBoolean
	SearchDate
	SearchTexts
	SearchNumbers
	SearchHash
	SearchHashes
	SearchGroups
)

// SearchValue 保存已校验的标量或列表；Null 仅用于明确允许 eq/ne null 的字段。
type SearchValue struct {
	Kind    SearchValueKind
	Null    bool
	Text    string
	Number  float64
	Flag    bool
	Date    time.Time
	Texts   []string
	Numbers []float64
	Hash    []byte
	Hashes  [][]byte
	Groups  []SearchBranch `json:",omitempty"`
}

// SearchCondition 表示一个字段的一个操作，同字段多个操作按 AND 组合。
type SearchCondition struct {
	Field    SearchField
	Operator SearchOperator
	Value    SearchValue
}

// SearchBranch 的普通 or 只允许出现在顶层，智能相簿的有限分组由 SearchGroups 单独校验。
type SearchBranch struct{ Conditions []SearchCondition }

// StructuredSearch 保存新形状及其经过用例解析的偏移；Cursor/Page 保留未提供与显式值的区别。
// Seed 仅由目录分流设置，不是公开排序表达式。
type StructuredSearch struct {
	CacheAlbumCount                 bool `json:"-"`
	Browse                          AlbumBrowse
	Ratings                         []int32
	Filter                          SearchBranch
	Or                              []SearchBranch
	Size, Offset                    int64
	Page                            *int64
	Cursor                          *string
	OrderField                      string
	Ascending, WithEXIF, WithPeople bool
	WithStacked                     *bool
	Seed                            string
}

// ExploreQuery 只传入专题和本轮随机顺序，资产范围由当前账号决定。
type ExploreQuery struct {
	Personalize                bool // 仅允许本人会话读写探索推荐历史。
	Mode, Theme, Anchor, After string
	Seed                       uint32
	// 仅允许服务端提供当前模型及固定专题向量。
	Model   string
	Vectors []string
}

// ExploreTheme 的总量来自全部命中项，IDs 只提供封面轮换候选。
type ExploreTheme struct {
	ZH    string   `json:"zh,omitempty"`
	EN    string   `json:"en,omitempty"`
	Total int      `json:"total"`
	IDs   []string `json:"ids"`
}

// CollectionSearch 的探索、相簿并集和待整理是互斥范围。动态搜索只提供排除项，不能扩大读取权限。
type CollectionSearch struct {
	Explore               *ExploreQuery
	SuggestionAfter       *PendingCursor
	Oldest                bool
	Exclusions            *CollectionSearch
	CoverRatios           []float64
	ShuffleSeed           *uint32
	AlbumRatings          []int32
	Mode                  string // 空值保留首屏精确总数；page 只查列表，count 只统计待整理，latestPhotos 和 latestCover 读取本人最新照片和封面。
	Page                  int64
	AlbumIDs, ExcludedIDs []string
	Legacy                []MetadataSearch
	Structured            []StructuredSearch
}

// PendingCursor 仅表示待整理建议上一页最后一张的精确时间和 ID，分页时仍重新计算权限与排除条件。
type PendingCursor struct {
	TakenAt time.Time
	ID      string
}

// PendingSuggestion 只包含本人时间线分组需要的字段，不加载缩略图、人员或关联资产。
type PendingSuggestion struct {
	ID               string    `json:"id"`
	OriginalPath     string    `json:"originalPath"`
	OriginalFileName string    `json:"originalFileName"`
	Type             string    `json:"type"`
	FileCreatedAt    time.Time `json:"fileCreatedAt"`
	Make             *string   `json:"make,omitempty"`
	Model            *string   `json:"model,omitempty"`
	City             *string   `json:"city,omitempty"`
	Latitude         *float64  `json:"latitude,omitempty"`
	Longitude        *float64  `json:"longitude,omitempty"`
}

// PendingAlbumDay 按 UTC 日拆分私有普通相簿，避免把相隔数月的两次拍摄连成同一段。
type PendingAlbumDay struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Start     time.Time `json:"start"`
	End       time.Time `json:"end"`
	Latitude  *float64  `json:"latitude,omitempty"`
	Longitude *float64  `json:"longitude,omitempty"`
}

type ExplorePhoto struct {
	Revision float64 `json:"revision"`
	ID       string  `json:"id"`
	Day      string  `json:"day"`
}

type ExploreStory struct {
	Kind   string         `json:"kind"`
	ZH     string         `json:"zh"`
	EN     string         `json:"en"`
	Photos []ExplorePhoto `json:"photos"`
}

// ShareDelta 将确认绑定到本次预览的相簿和新增资产集合。
type ShareDelta struct {
	Count    int64  `json:"count"`
	Revision string `json:"revision"`
}

// AlbumMediaFilter 与统计接口共用两种规则，空值表示该条规则无效或无权访问。
type AlbumMediaFilter struct {
	Legacy     *MetadataSearch
	Structured *StructuredSearch
}

type AlbumMedia struct {
	Image bool `json:"image"`
	Video bool `json:"video"`
}
