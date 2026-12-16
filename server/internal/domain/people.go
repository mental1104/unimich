package domain

import "time"

// Person 是指定 owner 的人物命名版本；ID 对应 person_group，FaceID 是特征面孔而非资产 ID。
type Person struct {
	ID          string             `json:"personGroupId"`
	OwnerID     string             `json:"ownerId"`
	Name        string             `json:"name"`
	BirthDate   *string            `json:"birthDate"`
	Thumbnail   string             `json:"thumbnailPath"`
	FaceID      *string            `json:"faceAssetId"`
	Hidden      bool               `json:"isHidden"`
	Favorite    bool               `json:"isFavorite"`
	Color       *string            `json:"color"`
	UpdatedAt   time.Time          `json:"updatedAt"`
	OtherPeople []OtherPerson      `json:"otherPeople"`
	SharedBy    []PersonSharedUser `json:"sharedBy"`
	SharedWith  []PersonSharedUser `json:"sharedWith"`
}

// OtherPerson 是共享发送者的独立命名，不与查看者本人的名称合并。
type OtherPerson struct {
	SharedByID string  `json:"sharedById"`
	Role       string  `json:"role"`
	Name       string  `json:"name"`
	BirthDate  *string `json:"birthDate"`
}

// PersonSharedUser 仅包含 mapUser 的公开字段和此共享的角色，不携带认证或管理资料。
type PersonSharedUser struct {
	ID               string  `json:"id"`
	Email            string  `json:"email"`
	Name             string  `json:"name"`
	ProfileImagePath string  `json:"profileImagePath"`
	AvatarColor      *string `json:"avatarColor"`
	ProfileChangedAt string  `json:"profileChangedAt"`
	Role             string  `json:"role"`
}

// PersonPatch 的指针区分省略；SetBirthDate/SetColor 区分清空和保持，OwnerID 只用于原 userId override。
type PersonPatch struct {
	Name                           *string
	BirthDate                      *string
	Hidden, Favorite               *bool
	Color, FeatureAssetID, OwnerID *string
	SetBirthDate, SetColor         bool
}

// PeopleQuery 保留分页、可见性、共享和相似排序；ClosestFaceID 对应旧 closestAssetId 的实际 face-search 语义。
type PeopleQuery struct {
	Ignored                                                        *bool
	WebOrder, Grouped                                              bool
	Recent                                                         bool
	Ratings                                                        []int32
	Page                                                           int64
	Size                                                           int32
	WithHidden                                                     bool
	Hidden, Favorite                                               *bool
	Name, SharedByID, SharedWithID, ClosestPersonID, ClosestFaceID *string
}

// PeoplePage 的 Total/Hidden 是隐藏过滤前的计数，People 只包含当前分页。
type PeoplePage struct {
	Total, Hidden int64
	People        []Person
	HasNextPage   bool
}
