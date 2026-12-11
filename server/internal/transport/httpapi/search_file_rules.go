package httpapi

import (
	"encoding/json"
	"strings"
)

// presetFileRule 仅扩展 Fork 保存规则；不改变官方筛选 API 的操作符或通配符语义。
func presetFileRule(key string, raw json.RawMessage) error {
	object, err := presetObject(raw)
	if err != nil || len(object) != 2 {
		return invalidBody()
	}
	if key == "fileName" {
		if _, err = presetEnum(object["operator"], "contains", "startsWith", "endsWith"); err != nil {
			return err
		}
		items, err := presetArray(object["values"], 1, 20, false)
		if err != nil {
			return err
		}
		for _, item := range items {
			value, err := presetText(item, 1, 256, false)
			if err != nil || strings.TrimSpace(value) == "" || strings.ContainsRune(value, 0) {
				return invalidBody()
			}
		}
		return nil
	}
	path, err := presetText(object["path"], 1, 4096, false)
	if err != nil || !strings.HasPrefix(path, "/") || strings.ContainsRune(path, 0) {
		return invalidBody()
	}
	for _, segment := range strings.Split(path, "/") {
		if segment == "." || segment == ".." {
			return invalidBody()
		}
	}
	var recursive bool
	if len(object["recursive"]) == 0 || presetNull(object["recursive"]) || json.Unmarshal(object["recursive"], &recursive) != nil {
		return invalidBody()
	}
	return nil
}
