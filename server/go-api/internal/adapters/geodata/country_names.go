// Package geodata 从原公开资源加载国家名，不连接外部地理服务，不读取用户媒体。
package geodata

import (
	"bufio"
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// CountryNames 按原服务第一次成功读取后缓存；mutex 保护并发首次加载，失败不缓存空目录。
type CountryNames struct {
	path           string
	mu             sync.Mutex
	alpha2, alpha3 map[string]string
}

// NewCountryNames 使用原 IMMICH_BUILD_DATA 对应 buildFolder 构造资源位置；不提前读文件或隐藏缺失。
func NewCountryNames(buildFolder string) *CountryNames {
	return &CountryNames{path: filepath.Join(buildFolder, "geodata", "countryInfo.txt")}
}

// CountryName 在 ctx 下读取 code 的公开名称，alpha3 控制原代码表；文件错误保持可重试，未知代码返回 nil。
func (c *CountryNames) CountryName(ctx context.Context, code string, alpha3 bool) (*string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if e := ctx.Err(); e != nil {
		return nil, e
	}
	if c.alpha2 == nil {
		file, e := os.Open(c.path)
		if e != nil {
			return nil, e
		}
		defer file.Close()
		first, second := map[string]string{}, map[string]string{}
		scanner := bufio.NewScanner(file)
		for scanner.Scan() {
			if e := ctx.Err(); e != nil {
				return nil, e
			}
			line := scanner.Text()
			if strings.HasPrefix(line, "#") {
				continue
			}
			fields := strings.SplitN(line, "\t", 6)
			if len(fields) < 5 {
				continue
			}
			name := strings.TrimSpace(fields[4])
			if name == "" {
				continue
			}
			if fields[0] != "" {
				first[fields[0]] = name
			}
			if fields[1] != "" {
				second[fields[1]] = name
			}
		}
		if e := scanner.Err(); e != nil {
			return nil, e
		}
		c.alpha2, c.alpha3 = first, second
	}
	names := c.alpha2
	if alpha3 {
		names = c.alpha3
	}
	value, exists := names[code]
	if !exists {
		return nil, nil
	}
	return &value, nil
}
