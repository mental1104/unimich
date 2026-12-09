package domain

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
)

// NewFutoUUID 生成原远端/本地身份要求的随机 v4 UUID，不依赖数据库序列或时间。
func NewFutoUUID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = b[6]&15 | 64
	b[8] = b[8]&63 | 128
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:])
}

// FutoJSON 编码已建模公开值，保留 HTML 和分隔符字面值；用于原 JSON 事件名与本地元信息。
// 它不把字面反斜杠-u 当作 Unicode 转义，也不解析或执行任意脚本。
func FutoJSON(value any) (json.RawMessage, error) {
	var buffer bytes.Buffer
	e := json.NewEncoder(&buffer)
	e.SetEscapeHTML(false)
	if err := e.Encode(value); err != nil {
		return nil, err
	}
	raw := bytes.TrimSuffix(buffer.Bytes(), []byte{'\n'})
	out := make([]byte, 0, len(raw))
	for i := 0; i < len(raw); i++ {
		if raw[i] == '\\' && i+1 < len(raw) {
			if raw[i+1] == '\\' {
				out = append(out, raw[i], raw[i+1])
				i++
				continue
			}
			if i+5 < len(raw) && raw[i+1] == 'u' && string(raw[i+2:i+5]) == "202" && (raw[i+5] == '8' || raw[i+5] == '9') {
				r := []byte("\u2028")
				if raw[i+5] == '9' {
					r = []byte("\u2029")
				}
				out = append(out, r...)
				i += 5
				continue
			}
		}
		out = append(out, raw[i])
	}
	return out, nil
}

// MergeFutoJSON 按对象展开顺序合并公开 JSON；覆盖不改变首见位置，整数属性按 JS 顺序排前。
// objects 必须为有效对象，nil 表示原 undefined；字段原始 JSON 保留，错误返回调用者。
func MergeFutoJSON(objects ...json.RawMessage) (json.RawMessage, error) {
	keys := []string{}
	values := map[string]json.RawMessage{}
	for _, raw := range objects {
		if len(raw) == 0 {
			continue
		}
		d := json.NewDecoder(bytes.NewReader(raw))
		t, e := d.Token()
		if e != nil {
			return nil, e
		}
		if t != json.Delim('{') {
			return nil, fmt.Errorf("backup JSON object required")
		}
		for d.More() {
			token, e := d.Token()
			if e != nil {
				return nil, e
			}
			key := token.(string)
			var value json.RawMessage
			if e := d.Decode(&value); e != nil {
				return nil, e
			}
			if _, exists := values[key]; !exists {
				keys = append(keys, key)
			}
			values[key] = value
		}
		if _, e := d.Token(); e != nil {
			return nil, e
		}
	}
	// Object.keys 会将合法数组索引升序置前，其余属性保持首次插入顺序。
	index := func(key string) (uint64, bool) {
		n, e := strconv.ParseUint(key, 10, 32)
		return n, e == nil && n < 4294967295 && strconv.FormatUint(n, 10) == key
	}
	sort.SliceStable(keys, func(i, j int) bool {
		a, ai := index(keys[i])
		b, bi := index(keys[j])
		if ai && bi {
			return a < b
		}
		return ai && !bi
	})
	var out bytes.Buffer
	out.WriteByte('{')
	for i, key := range keys {
		if i > 0 {
			out.WriteByte(',')
		}
		k, _ := FutoJSON(key)
		out.Write(k)
		out.WriteByte(':')
		out.Write(values[key])
	}
	out.WriteByte('}')
	return out.Bytes(), nil
}

// DeleteFutoJSON 从公开对象 raw 中删除 key，保留其余字段顺序；用于原对象 rest 展开事件名。
// raw 必须为有效 JSON 对象，返回错误时调用方不得广播部分对象。
func DeleteFutoJSON(raw json.RawMessage, key string) (json.RawMessage, error) {
	d := json.NewDecoder(bytes.NewReader(raw))
	token, e := d.Token()
	if e != nil {
		return nil, e
	}
	if token != json.Delim('{') {
		return nil, fmt.Errorf("backup JSON object required")
	}
	var out bytes.Buffer
	out.WriteByte('{')
	first := true
	for d.More() {
		token, e = d.Token()
		if e != nil {
			return nil, e
		}
		var value json.RawMessage
		if e = d.Decode(&value); e != nil {
			return nil, e
		}
		if token.(string) == key {
			continue
		}
		if !first {
			out.WriteByte(',')
		}
		first = false
		encoded, _ := FutoJSON(token.(string))
		out.Write(encoded)
		out.WriteByte(':')
		out.Write(value)
	}
	if _, e = d.Token(); e != nil {
		return nil, e
	}
	out.WriteByte('}')
	return out.Bytes(), nil
}
