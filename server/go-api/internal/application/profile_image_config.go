package application

import (
	"context"
	"fmt"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"math"
)

// ProfileImageOptions 在 ctx 下从原默认值/数据库/文件合并配置投影当前头像选项；不依赖 HTTP 管理员身份或静态副本。
func (s *ServerInfo) ProfileImageOptions(ctx context.Context) (domain.ProfileImageOptions, error) {
	config, e := s.Configuration(ctx, "admin", false)
	if e != nil {
		return domain.ProfileImageOptions{}, e
	}
	colour, okColour := configValue(config, "image", "colorspace").(string)
	format, okFormat := configValue(config, "image", "thumbnail", "format").(string)
	size, okSize := configValue(config, "image", "thumbnail", "size").(float64)
	quality, okQuality := configValue(config, "image", "thumbnail", "quality").(float64)
	progressive, okProgressive := configValue(config, "image", "thumbnail", "progressive").(bool)
	if !okColour || !okFormat || !okSize || !okQuality || !okProgressive || (colour != "srgb" && colour != "p3") || (format != "jpeg" && format != "webp" && format != "jxl") || math.Trunc(size) != size || size < 1 || size > 9007199254740991 || math.Trunc(quality) != quality || quality < 1 || quality > 100 {
		return domain.ProfileImageOptions{}, fmt.Errorf("invalid profile image configuration")
	}
	return domain.ProfileImageOptions{Colorspace: colour, Format: format, Size: int64(size), Quality: int64(quality), Progressive: progressive}, nil
}
