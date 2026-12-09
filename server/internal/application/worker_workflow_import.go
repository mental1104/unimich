package application

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"

	"github.com/mental1104/immich/server/internal/ports"
)

// WorkerWorkflowImport 装配原核心/外部插件导入生命周期，单目录失败只记录、不阻止后续目录。
type WorkerWorkflowImport struct {
	store ports.WorkerWorkflowImportStore
	files ports.WorkerWorkflowImportFiles
}

// NewWorkerWorkflowImport 借用 store/files；实际启动由调用方在原 PluginSync 顺序执行。
func NewWorkerWorkflowImport(store ports.WorkerWorkflowImportStore, files ports.WorkerWorkflowImportFiles) *WorkerWorkflowImport {
	return &WorkerWorkflowImport{store: store, files: files}
}

// Sync 在 ctx 下持有原数据库锁；development 只强制核心目录，externalAllowed 控制外部安装目录。
// 返回本轮实际错误以便日志记录，不把吞错的原单目录生命周期解释为成功导入。
func (s *WorkerWorkflowImport) Sync(ctx context.Context, core, external string, development, externalAllowed bool) []error {
	var failures []error
	err := s.store.LockWorkerWorkflowImport(ctx, func(ctx context.Context) error {
		if err := s.folder(ctx, core, development); err != nil {
			failures = append(failures, err)
		}
		if externalAllowed && external != "" {
			dirs, err := s.files.WorkerWorkflowDirectories(ctx, external)
			if err != nil {
				failures = append(failures, err)
			} else {
				for _, folder := range dirs {
					if err = s.folder(ctx, folder, false); err != nil {
						failures = append(failures, err)
					}
				}
			}
		}
		return nil
	})
	if err != nil {
		failures = append(failures, err)
	}
	return failures
}

// folder 沿原顺序读清单/hash、校验、读 WASM、事务升级；hash 命中时不检查文件是否仍存在。
func (s *WorkerWorkflowImport) folder(ctx context.Context, folder string, force bool) error {
	bytes, err := s.files.ReadWorkerWorkflowFile(ctx, folder+"/manifest.json")
	if err != nil {
		return err
	}
	hash := sha256.Sum256(bytes)
	if !force {
		known, err := s.store.WorkerWorkflowManifestKnown(ctx, hash[:])
		if err != nil {
			return err
		}
		if known {
			return nil
		}
	}
	manifest, err := ParseWorkerWorkflowManifest(bytes)
	if err != nil {
		return fmt.Errorf("Invalid plugin manifest at %s: %w", folder, err)
	}
	var value struct {
		Path string `json:"wasmPath"`
	}
	if err = json.Unmarshal(manifest, &value); err != nil {
		return err
	}
	wasm, err := s.files.ReadWorkerWorkflowFile(ctx, folder+"/"+value.Path)
	if err != nil {
		return err
	}
	return s.store.ImportWorkerWorkflowPlugin(ctx, manifest, wasm, hash[:])
}

// workerWorkflowObject 验证对象并返回独立 JSON 字段；不把数组/null 当成 Zod object。
func workerWorkflowObject(raw json.RawMessage) (map[string]json.RawMessage, error) {
	var out map[string]json.RawMessage
	if len(raw) == 0 || raw[0] != '{' || json.Unmarshal(raw, &out) != nil {
		return nil, errors.New("expected object")
	}
	return out, nil
}

// workerWorkflowText 验证字段 key 的字符串及 min1 约束；required=false 时保留真正缺失。
func workerWorkflowText(input, out map[string]json.RawMessage, key string, required, min1 bool) error {
	raw, ok := input[key]
	if !ok && !required {
		return nil
	}
	var text string
	if !ok || json.Unmarshal(raw, &text) != nil || string(raw) == "null" || min1 && text == "" {
		return fmt.Errorf("invalid string %s", key)
	}
	out[key] = raw
	return nil
}

// workerWorkflowStrings 验证字符串数组；defaultEmpty 为 true 时原缺省会持久化为空数组。
func workerWorkflowStrings(input, out map[string]json.RawMessage, key string, defaultEmpty bool) error {
	raw, ok := input[key]
	if !ok {
		if defaultEmpty {
			out[key] = json.RawMessage(`[]`)
		}
		return nil
	}
	var items []json.RawMessage
	if json.Unmarshal(raw, &items) != nil || string(raw) == "null" {
		return fmt.Errorf("invalid array %s", key)
	}
	for _, v := range items {
		var text string
		if json.Unmarshal(v, &text) != nil || string(v) == "null" {
			return fmt.Errorf("invalid string %s", key)
		}
	}
	out[key] = raw
	return nil
}

// workerWorkflowOptionalBool 验证可选布尔；fallback 决定缺失时是否注入原默认 false。
func workerWorkflowOptionalBool(input, out map[string]json.RawMessage, key string, fallback bool) error {
	raw, ok := input[key]
	if !ok {
		if fallback {
			out[key] = json.RawMessage(`false`)
		}
		return nil
	}
	var value bool
	if json.Unmarshal(raw, &value) != nil || string(raw) == "null" {
		return fmt.Errorf("invalid boolean %s", key)
	}
	out[key] = raw
	return nil
}

// workerWorkflowJSONSchema 逐级投影原 JsonSchema DTO，保留 default 任意值，剥除未声明字段。
func workerWorkflowJSONSchema(raw json.RawMessage, property bool) (json.RawMessage, error) {
	input, err := workerWorkflowObject(raw)
	if err != nil {
		return nil, err
	}
	out := map[string]json.RawMessage{}
	if value, ok := input["type"]; ok {
		var text string
		if json.Unmarshal(value, &text) != nil || (text != "string" && text != "number" && text != "integer" && text != "boolean" && text != "object") {
			return nil, errors.New("invalid schema type")
		}
		out["type"] = value
	} else {
		out["type"] = json.RawMessage(`"object"`)
	}
	for _, key := range []string{"title", "description"} {
		if err = workerWorkflowText(input, out, key, property, false); err != nil {
			return nil, err
		}
	}
	if value, ok := input["default"]; ok {
		out["default"] = value
	}
	for _, key := range []string{"enum", "required"} {
		if err = workerWorkflowStrings(input, out, key, false); err != nil {
			return nil, err
		}
	}
	for _, key := range []string{"minimum", "maximum", "precision"} {
		if value, ok := input[key]; ok {
			var number float64
			if json.Unmarshal(value, &number) != nil || string(value) == "null" {
				return nil, errors.New("invalid schema number")
			}
			out[key] = value
		} else if key == "precision" {
			out[key] = json.RawMessage(`1`)
		}
	}
	if err = workerWorkflowOptionalBool(input, out, "array", false); err != nil {
		return nil, err
	}
	if value, ok := input["uiHint"]; ok {
		hint, err := workerWorkflowObject(value)
		if err != nil {
			return nil, err
		}
		clean := map[string]json.RawMessage{}
		if err = workerWorkflowText(hint, clean, "type", false, false); err != nil {
			return nil, err
		}
		if order, ok := hint["order"]; ok {
			var n float64
			if json.Unmarshal(order, &n) != nil || string(order) == "null" || n != float64(int64(n)) || n > 9007199254740991 || n < -9007199254740991 {
				return nil, errors.New("invalid uiHint order")
			}
			clean["order"] = order
		}
		out["uiHint"], _ = json.Marshal(clean)
	}
	if value, ok := input["properties"]; ok {
		children, err := workerWorkflowObject(value)
		if err != nil {
			return nil, err
		}
		clean := map[string]json.RawMessage{}
		for key, child := range children {
			clean[key], err = workerWorkflowJSONSchema(child, true)
			if err != nil {
				return nil, err
			}
		}
		out["properties"], _ = json.Marshal(clean)
	}
	return json.Marshal(out)
}

// ParseWorkerWorkflowManifest 验证原 manifest 支持的完整字段、默认值和递归 schema；只返回剥除未知键后的清单。
func ParseWorkerWorkflowManifest(raw []byte) (json.RawMessage, error) {
	var root json.RawMessage
	if err := json.Unmarshal(raw, &root); err != nil {
		return nil, err
	}
	input, err := workerWorkflowObject(root)
	if err != nil {
		return nil, err
	}
	out := map[string]json.RawMessage{}
	for _, key := range []string{"name", "version", "title", "description", "wasmPath", "author"} {
		if err = workerWorkflowText(input, out, key, true, true); err != nil {
			return nil, err
		}
	}
	var name, version string
	json.Unmarshal(out["name"], &name)
	json.Unmarshal(out["version"], &version)
	if !regexp.MustCompile(`^[a-z0-9-]+[a-z0-9]$`).MatchString(name) {
		return nil, errors.New("invalid plugin name")
	}
	if !regexp.MustCompile(`^(0|[1-9]\d*)\.(0|[1-9]\d*)\.(0|[1-9]\d*)(?:-((?:0|[1-9]\d*|\d*[a-zA-Z-][0-9a-zA-Z-]*)(?:\.(?:0|[1-9]\d*|\d*[a-zA-Z-][0-9a-zA-Z-]*))*))?(?:\+([0-9a-zA-Z-]+(?:\.[0-9a-zA-Z-]+)*))?$`).MatchString(version) {
		return nil, errors.New("invalid plugin version")
	}
	for _, key := range []string{"methods", "templates"} {
		value, ok := input[key]
		if !ok {
			value = json.RawMessage(`[]`)
		}
		var rows []json.RawMessage
		if json.Unmarshal(value, &rows) != nil || string(value) == "null" {
			return nil, fmt.Errorf("invalid %s", key)
		}
		clean := make([]json.RawMessage, 0, len(rows))
		names := map[string]bool{}
		for _, row := range rows {
			item, err := workerWorkflowObject(row)
			if err != nil {
				return nil, err
			}
			result := map[string]json.RawMessage{}
			for _, field := range []string{"name", "title", "description"} {
				if err = workerWorkflowText(item, result, field, true, true); err != nil {
					return nil, err
				}
			}
			if key == "methods" {
				if _, ok := item["types"]; !ok {
					return nil, errors.New("missing method types")
				}
				if err = workerWorkflowStrings(item, result, "types", false); err != nil {
					return nil, err
				}
				var types []string
				json.Unmarshal(result["types"], &types)
				if len(types) == 0 {
					return nil, errors.New("empty method types")
				}
				for _, kind := range types {
					if kind != "AssetV1" {
						return nil, errors.New("invalid method type")
					}
				}
				if err = workerWorkflowOptionalBool(item, result, "hostFunctions", true); err != nil {
					return nil, err
				}
				if err = workerWorkflowStrings(item, result, "allowedHosts", true); err != nil {
					return nil, err
				}
				if err = workerWorkflowStrings(item, result, "uiHints", false); err != nil {
					return nil, err
				}
				if schema, ok := item["schema"]; ok {
					if string(schema) == "null" {
						result["schema"] = schema
					} else {
						result["schema"], err = workerWorkflowJSONSchema(schema, false)
						if err != nil {
							return nil, err
						}
					}
				}
			} else {
				var name string
				json.Unmarshal(result["name"], &name)
				if names[name] {
					return nil, errors.New("duplicate template name")
				}
				names[name] = true
				if err = workerWorkflowText(item, result, "trigger", true, true); err != nil {
					return nil, err
				}
				var trigger string
				json.Unmarshal(result["trigger"], &trigger)
				if trigger != "AssetCreate" && trigger != "AssetMetadataExtraction" && trigger != "AssetOcrExtraction" && trigger != "AssetTagged" {
					return nil, errors.New("invalid template trigger")
				}
				if err = workerWorkflowStrings(item, result, "uiHints", true); err != nil {
					return nil, err
				}
				stepsRaw, ok := item["steps"]
				if !ok {
					return nil, errors.New("missing template steps")
				}
				var steps []json.RawMessage
				if json.Unmarshal(stepsRaw, &steps) != nil || string(stepsRaw) == "null" {
					return nil, errors.New("invalid template steps")
				}
				newSteps := make([]json.RawMessage, 0, len(steps))
				for _, step := range steps {
					fields, err := workerWorkflowObject(step)
					if err != nil {
						return nil, err
					}
					fresh := map[string]json.RawMessage{}
					if err = workerWorkflowText(fields, fresh, "method", true, true); err != nil {
						return nil, err
					}
					if err = workerWorkflowOptionalBool(fields, fresh, "enabled", false); err != nil {
						return nil, err
					}
					if config, ok := fields["config"]; ok {
						if string(config) != "null" {
							if _, err = workerWorkflowObject(config); err != nil {
								return nil, err
							}
						}
						fresh["config"] = config
					}
					bytes, _ := json.Marshal(fresh)
					newSteps = append(newSteps, bytes)
				}
				result["steps"], _ = json.Marshal(newSteps)
			}
			bytes, _ := json.Marshal(result)
			clean = append(clean, bytes)
		}
		out[key], _ = json.Marshal(clean)
	}
	return json.Marshal(out)
}
