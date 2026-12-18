package application

import "github.com/mental1104/immich/server/internal/domain"

// 只在原有档位末尾追加，保留已发布的索引、分片路径与旧客户端清单。
// 1 MB/s 下为音频、实时转码及短时抖动留出余量，低档同理按 0.5 MB/s 设计。
var mobileHEVC = [...]domain.HLSVariant{
	{Resolution: 720, Codec: "hevc", Bitrate: 1_650_000},
	{Resolution: 1080, Codec: "hevc", Bitrate: 2_800_000},
	{Resolution: 2160, Codec: "hevc", Bitrate: 0},
	{Resolution: 480, Codec: "hevc", Bitrate: 780_000},
}

func (s *HLS) mobileVariant(index int) bool {
	n := len(s.constants.Variants)
	return index >= n-len(mobileHEVC) && index < n
}

// AVPlayer 切档时可同时读取两个初始化片，旧请求按自身上下文和原超时结束。
func (s *HLS) rejectPreviousVariant(previous, next *int) bool {
	return previous != nil && (next == nil || (*previous != *next && !(s.mobileVariant(*previous) && s.mobileVariant(*next))))
}

// 原画权限固定绑定原画的位置，追加降级档时不能让旧索引绕过鉴权。
func (s *HLS) originalVariantIndex() int {
	return len(s.constants.Variants) - len(mobileHEVC) + 2
}
