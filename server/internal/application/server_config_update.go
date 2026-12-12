package application

import (
	"context"
	"encoding/json"
	"github.com/mental1104/immich/server/internal/domain"
	"reflect"
	"regexp"
	"strings"
)

// configDifference 将 value 与 defaults 按叶比较，只保存非空且非默认的已校验字段；数组完整保存。
func configDifference(value, defaults map[string]any) map[string]any {
	result := map[string]any{}
	for key, original := range defaults {
		current, exists := value[key]
		if !exists || current == nil || reflect.DeepEqual(current, original) {
			continue
		}
		if text, ok := current.(string); ok && text == "" {
			continue
		}
		if nested, ok := original.(map[string]any); ok {
			input, ok := current.(map[string]any)
			if !ok {
				continue
			}
			difference := configDifference(input, nested)
			if len(difference) > 0 {
				result[key] = difference
			}
		} else {
			result[key] = current
		}
	}
	return result
}

// StorageOptions 返回编译冻结的原存储模板选项，仅供编码，不修改共享切片。
func (s *ServerInfo) StorageOptions() map[string][]string { return s.data.StorageOptions }

// validStorageTemplate 验证常用严格变量、内置 block 及配对；完整 Handlebars 子表达式/上下文语义仍需后续对照。
func (s *ServerInfo) validStorageTemplate(text string) bool {
	known := map[string]bool{}
	for _, key := range []string{"filename", "ext", "filetype", "filetypefull", "assetId", "assetIdShort", "album", "make", "model", "lensModel"} {
		known[key] = true
	}
	for key, values := range s.data.StorageOptions {
		if key == "presetOptions" {
			continue
		}
		for _, value := range values {
			known[value] = true
			known["album-startDate-"+value] = true
			known["album-endDate-"+value] = true
		}
	}
	blocks := []string{}
	pattern := regexp.MustCompile(`\{\{\{?([\s\S]*?)\}\}\}?`)
	remainder := pattern.ReplaceAllString(text, "")
	if strings.Contains(remainder, "{{") || strings.Contains(remainder, "}}") {
		return false
	}
	for _, match := range pattern.FindAllStringSubmatch(text, -1) {
		value := strings.TrimSpace(match[1])
		if strings.HasPrefix(value, "!") {
			continue
		}
		fields := strings.Fields(value)
		if len(fields) == 0 {
			return false
		}
		first := fields[0]
		if strings.HasPrefix(first, "#") || strings.HasPrefix(first, "^") {
			name := first[1:]
			if name != "if" && name != "unless" && name != "each" && name != "with" {
				return false
			}
			blocks = append(blocks, name)
			continue
		}
		if strings.HasPrefix(first, "/") {
			if len(blocks) == 0 || blocks[len(blocks)-1] != first[1:] {
				return false
			}
			blocks = blocks[:len(blocks)-1]
			continue
		}
		if first == "else" {
			if len(blocks) == 0 {
				return false
			}
			continue
		}
		if !known[first] {
			return false
		}
	}
	return len(blocks) == 0
}

// UpdateConfiguration 在 ctx 下校验完整 input、保存与默认值的差异、重读有效配置后广播给原 worker。
// 数据库保存与 pubsub 按原先后顺序执行，发布失败返回错误但不假称已保存数据回滚。
func (s *ServerInfo) UpdateConfiguration(ctx context.Context, input map[string]any) (map[string]any, error) {
	next, e := s.normalizeConfig(input)
	if e != nil {
		return nil, e
	}
	if s.file != nil {
		return nil, fault(domain.Invalid, "Cannot update configuration while IMMICH_CONFIG_FILE is in use")
	}
	if primary, ok := configValue(next, "passkey", "domain").(string); ok {
		additional, _ := configValue(next, "passkey", "additionalDomains").([]any)
		for _, domainName := range additional {
			if name, ok := domainName.(string); ok && strings.TrimSuffix(name, "/") == strings.TrimSuffix(primary, "/") {
				return nil, invalidConfig()
			}
		}
	}
	old, e := s.Configuration(ctx, "admin", false)
	if e != nil {
		return nil, e
	}
	// 旧 SDK 可能只回传标准队列，保留未随请求发送的 Fork 配置。
	jobs := next["job"].(map[string]any)
	for _, name := range []string{"nikonPairing", "timelineDate"} {
		if _, sent := jobs[name]; !sent {
			jobs[name] = configValue(old, "job", name)
		}
	}
	if configValue(next, "oauth", "mobileOverrideEnabled") == true {
		redirect, _ := configValue(next, "oauth", "mobileRedirectUri").(string)
		if redirect != "" && !configURL(redirect) {
			return nil, invalidConfig()
		}
	}
	if configValue(next, "notifications", "smtp", "enabled") == true && !reflect.DeepEqual(configValue(next, "notifications", "smtp"), configValue(old, "notifications", "smtp")) {
		transport, _ := configValue(next, "notifications", "smtp", "transport").(map[string]any)
		if e = s.events.VerifySMTP(ctx, transport); e != nil {
			return nil, fault(domain.Invalid, "Invalid SMTP configuration")
		}
	}
	if s.environment.LogLevel != "" && !reflect.DeepEqual(next["logging"], old["logging"]) {
		return nil, fault(domain.Invalid, "Logging cannot be changed while the environment variable IMMICH_LOG_LEVEL is set.")
	}
	model, _ := configValue(next, "machineLearning", "clip", "modelName").(string)
	parts := strings.Split(model, "/")
	clean := strings.ReplaceAll(parts[len(parts)-1], ":", "_")
	found := false
	for _, name := range s.data.Models {
		if name == clean {
			found = true
		}
	}
	if !found {
		return nil, fault(domain.Invalid, "Unknown CLIP model: "+model+". Please check the model name for typos and confirm this is a supported model.")
	}
	template, _ := configValue(next, "storageTemplate", "template").(string)
	if !s.validStorageTemplate(template) {
		return nil, fault(domain.Invalid, "Invalid storage template")
	}
	raw, e := json.Marshal(configDifference(next, s.data.Defaults))
	if e != nil {
		return nil, e
	}
	if e = s.store.SaveServerConfig(ctx, raw); e != nil {
		return nil, e
	}
	effective, e := s.Configuration(ctx, "admin", false)
	if e != nil {
		return nil, e
	}
	if e = s.events.ConfigUpdated(ctx, old, effective); e != nil {
		return nil, e
	}
	return effective, nil
}

// RequirePasswordLogin 在 ctx 下检查实时有效配置，关闭时返回原 401，不创建或认证会话。
func (s *ServerInfo) RequirePasswordLogin(ctx context.Context) error {
	c, e := s.Configuration(ctx, "admin", false)
	if e != nil {
		return e
	}
	if configValue(c, "passwordLogin", "enabled") != true {
		return fault(domain.Unauthenticated, "Password login has been disabled")
	}
	return nil
}
