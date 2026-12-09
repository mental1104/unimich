package domain

// ProfileImageOptions 是原头像生成配置的具体投影，不允许客户端指定 ICC 路径、任意工具或编码参数名。
type ProfileImageOptions struct {
	Colorspace, Format string
	Size, Quality      int64
	Progressive        bool
}
