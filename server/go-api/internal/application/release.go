package application

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"regexp"
	"strconv"
	"strings"
)

// releasePattern 采用原严格SemVer的完整三段版本与ASCII预发布/build标识，不使用宽松缺段补零。
var releasePattern = regexp.MustCompile(`^v?(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(?:-([0-9A-Za-z-]+(?:\.[0-9A-Za-z-]+)*))?(?:\+[0-9A-Za-z-]+(?:\.[0-9A-Za-z-]+)*)?$`)

// releaseVersion 解析原SemVer安全整数和预发布标识，返回DTO及是否预发布；build不进入原DTO或版本比较。
func releaseVersion(raw string) (domain.ReleaseVersion, bool, error) {
	invalid := errors.New("invalid release version")
	if len(raw) > 256 {
		return domain.ReleaseVersion{}, false, invalid
	}
	// 原SemVer构造器先trim；显式列出JS空白，避免Go额外接受U+0085等字符。
	raw = strings.TrimFunc(raw, func(c rune) bool {
		return c == '\uFEFF' || c == '\u00A0' || c == '\u1680' || c >= '\u2000' && c <= '\u200A' || c == '\u2028' || c == '\u2029' || c == '\u202F' || c == '\u205F' || c == '\u3000' || c == ' ' || c == '\t' || c == '\n' || c == '\v' || c == '\f' || c == '\r'
	})
	parts := releasePattern.FindStringSubmatch(raw)
	if parts == nil {
		return domain.ReleaseVersion{}, false, invalid
	}
	values := [3]int64{}
	for i := range values {
		n, e := strconv.ParseInt(parts[i+1], 10, 64)
		if e != nil || n > 9007199254740991 {
			return domain.ReleaseVersion{}, false, invalid
		}
		values[i] = n
	}
	result := domain.ReleaseVersion{Major: values[0], Minor: values[1], Patch: values[2], FeatureLevel: 2}
	if parts[4] == "" {
		return result, false, nil
	}
	identifiers := strings.Split(parts[4], ".")
	for i, id := range identifiers {
		numeric := true
		for _, c := range id {
			if c < '0' || c > '9' {
				numeric = false
				break
			}
		}
		var value any = id
		if numeric {
			if len(id) > 1 && id[0] == '0' {
				return domain.ReleaseVersion{}, false, invalid
			}
			if number, e := strconv.ParseInt(id, 10, 64); e == nil && number < 9007199254740991 {
				value = number
			}
		}
		if i == 1 {
			result.Prerelease = value
		}
	}
	return result, true, nil
}

// releaseEvent 将原metadata和channel变为相对于固定官方3.4.2的通知，保留npm-semver diff的预发布到正式版特例。
func releaseEvent(channel string, metadata map[string]json.RawMessage) (*domain.ReleaseNotification, error) {
	var raw string
	if json.Unmarshal(metadata["releaseVersion"], &raw) != nil {
		return nil, errors.New("invalid release metadata")
	}
	version, pre, err := releaseVersion(raw)
	if err != nil {
		return nil, err
	}
	current := domain.ReleaseVersion{Major: 3, Minor: 4, Patch: 2, FeatureLevel: 2}
	greater := version.Major > 3 || version.Major == 3 && (version.Minor > 4 || version.Minor == 4 && version.Patch > 2)
	notification := &domain.ReleaseNotification{IsAvailable: greater && (!pre || channel == "releaseCandidate"), CheckedAt: metadata["checkedAt"], ServerVersion: current, ReleaseVersion: version}
	kind, prefix := "", ""
	if greater && pre {
		prefix = "pre"
	}
	// 原diff在低版本只有major且为预发布时，将升到任意正式版本归类major。
	if !greater && pre && version.Minor == 0 && version.Patch == 0 {
		kind = "major"
	} else if version.Major != 3 {
		kind = prefix + "major"
	} else if version.Minor != 4 {
		kind = prefix + "minor"
	} else if version.Patch != 2 {
		kind = prefix + "patch"
	} else if pre {
		kind = "patch"
	}
	if kind != "" {
		notification.Type = &kind
	}
	return notification, nil
}

// ReleaseOnConnect 在ctx下先读实际开关，再读已有版本元数据；缺失不发通知，错误由Socket连接入口保留原拒绝顺序。
// 不抓取GitHub、不写版本记录或发起检查作业，发布检查仍归冻结worker所有。
func (s *ServerInfo) ReleaseOnConnect(ctx context.Context) (*domain.ReleaseNotification, error) {
	config, err := s.Configuration(ctx, "admin", false)
	if err != nil {
		return nil, err
	}
	enabled, _ := json.Marshal(configValue(config, "newVersionCheck", "enabled"))
	if !domain.JSONTruthy(enabled) {
		return nil, nil
	}
	raw, err := s.store.ServerMetadata(ctx, "version-check-state")
	if err != nil {
		return nil, err
	}
	if len(raw) == 0 || !domain.JSONTruthy(raw) {
		return nil, nil
	}
	var metadata map[string]json.RawMessage
	if err = json.Unmarshal(raw, &metadata); err != nil {
		return nil, err
	}
	channel, _ := configValue(config, "newVersionCheck", "channel").(string)
	return releaseEvent(channel, metadata)
}
