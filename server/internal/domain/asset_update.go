package domain

// AssetFieldsPatch 保存已声明的核心资产写入；Set 标记用于区分未提供与显式清空。
type AssetFieldsPatch struct {
	Favorite     *bool
	Visibility   *string
	SetMotion    bool
	MotionID     *string
	SetDuplicate bool
	DuplicateID  *string
}

// EXIFPatch 保存用户编辑的原始日期和具体值，日期字符串继续交给原 PostgreSQL 类型解析。
// RatingSet 区分未提供与 null，Zone 只由已验证请求或原固定时区提取规则构造。
type EXIFPatch struct {
	RelativeMinutes         int64
	Description, Date, Zone *string
	Latitude, Longitude     *float64
	RatingSet               bool
	Rating                  *int32
}

// AssetUpdate 保存单项或批量更新；IDs 只来自已验证 UUID，Relative 是分钟偏移，Zone 为批量显式时区。
type AssetUpdate struct {
	IDs      []string
	Fields   AssetFieldsPatch
	EXIF     EXIFPatch
	Relative *int64
	Zone     *string
}

// AssetMutationState 提供关联前的最小资产状态，不读取照片内容或原片凭据。
type AssetMutationState struct {
	ID, OwnerID, Type, Visibility, OriginalPath string
	MotionID                                    *string
}
