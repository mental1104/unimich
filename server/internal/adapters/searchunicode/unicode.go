package searchunicode

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"github.com/mental1104/immich/server/internal/domain"
	"os/exec"
	"regexp"
	"strings"
	"sync"
)

var negativeQuery = regexp.MustCompile(`没有|不含|不是|不要|无雪|\b(?:without|not|no)\b`)
var stopWords = map[string]bool{"的": true, "和": true, "在": true, "有": true, "一个": true, "一张": true, "照片": true, "图片": true, "画面": true, "photo": true, "picture": true, "image": true, "the": true, "of": true, "in": true, "on": true, "and": true, "with": true}

// Native 持有原生 ICU 工具路径和已解析区域别名，业务查询与 SQL 仍在 Go 中完成。
// mu 保护一次成功加载的 country 映射，失败时不缓存错误，后续请求仍可按原工具重试。
type Native struct {
	path      string
	mu        sync.Mutex
	countries map[string][]string
}

// New 使用固定 path 初始化文本适配器，不在构造阶段启动进程或接触媒体文件。
func New(path string) *Native { return &Native{path: path} }

// invoke 在 ctx 下调用唯一内部工具，input 只写 stdin；失败不记录原查询或调用可能不同的系统工具。
func (n *Native) invoke(ctx context.Context, input string, args ...string) ([]byte, error) {
	command := exec.CommandContext(ctx, n.path, args...)
	command.Stdin = bytes.NewBufferString(input)
	var stderr bytes.Buffer
	command.Stderr = &stderr
	value, e := command.Output()
	if e != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, errors.New("search Unicode helper failed")
	}
	return value, nil
}

// HybridQuery 在 ctx 下取得同版本 ICU 结果，再按原顺序应用否定、短 Han、停用词与八项上限。
// 完整 query 只供字面排名，模型编码仍使用调用者原 input。
func (n *Native) HybridQuery(ctx context.Context, input string) (domain.HybridSearchQuery, error) {
	raw, e := n.invoke(ctx, input)
	if e != nil {
		return domain.HybridSearchQuery{}, e
	}
	var value struct {
		Query       string   `json:"query"`
		UTF16Length int      `json:"utf16Length"`
		ShortHan    bool     `json:"shortHan"`
		Words       []string `json:"words"`
	}
	if json.Unmarshal(raw, &value) != nil {
		return domain.HybridSearchQuery{}, errors.New("invalid search Unicode response")
	}
	out := domain.HybridSearchQuery{Query: value.Query, Terms: []string{}}
	if value.UTF16Length > 256 || negativeQuery.MatchString(value.Query) {
		return out, nil
	}
	if value.ShortHan {
		out.Terms = append(out.Terms, value.Query)
		return out, nil
	}
	seen := map[string]bool{}
	for _, term := range value.Words {
		if !seen[term] && !stopWords[term] {
			out.Terms = append(out.Terms, term)
			seen[term] = true
		}
		if len(out.Terms) == 8 {
			break
		}
	}
	return out, nil
}

// CountryNames 在 ctx 下懒加载固定区域表，返回 term 对应的独立别名切片；不让调用者修改内部映射。
func (n *Native) CountryNames(ctx context.Context, term string) ([]string, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.countries == nil {
		raw, e := n.invoke(ctx, "", "countries")
		if e != nil {
			return nil, e
		}
		var rows [][]string
		if json.Unmarshal(raw, &rows) != nil {
			return nil, errors.New("invalid country name response")
		}
		values := make(map[string][]string, len(rows)*2)
		for _, row := range rows {
			if len(row) != 2 || row[0] == "" || row[1] == "" {
				return nil, errors.New("invalid country aliases")
			}
			for _, name := range row {
				values[name] = append([]string{}, row...)
			}
		}
		n.countries = values
	}
	return append([]string{}, n.countries[term]...), nil
}

// Lower 在 ctx 下批量转换 names，空输入不启动进程；PostgreSQL text 的非 NUL 边界由帧编码显式落实。
func (n *Native) Lower(ctx context.Context, names []string) ([]string, error) {
	if len(names) == 0 {
		return []string{}, nil
	}
	for _, name := range names {
		if strings.IndexByte(name, 0) >= 0 {
			return nil, errors.New("invalid Unicode name frame")
		}
	}
	raw, e := n.invoke(ctx, strings.Join(names, "\x00"), "lower")
	if e != nil {
		return nil, e
	}
	var result []string
	if json.Unmarshal(raw, &result) != nil || len(result) != len(names) {
		return nil, errors.New("invalid Unicode lowercase response")
	}
	return result, nil
}

// SortedIndices 在 ctx 下返回原 en-US localeCompare 的稳定排序下标；不改变 names，空输入不启动工具。
// 下标必须是完整置换，避免工具协议损坏时错选资产封面；NUL 不属于 PostgreSQL text 合法输入。
func (n *Native) SortedIndices(ctx context.Context, names []string) ([]int, error) {
	if len(names) == 0 {
		return []int{}, nil
	}
	for _, name := range names {
		if strings.IndexByte(name, 0) >= 0 {
			return nil, errors.New("invalid Unicode sort frame")
		}
	}
	raw, err := n.invoke(ctx, strings.Join(names, "\x00"), "sort")
	if err != nil {
		return nil, err
	}
	var indices []int
	if json.Unmarshal(raw, &indices) != nil || len(indices) != len(names) {
		return nil, errors.New("invalid Unicode sort response")
	}
	seen := make([]bool, len(names))
	for _, index := range indices {
		if index < 0 || index >= len(names) || seen[index] {
			return nil, errors.New("invalid Unicode sort permutation")
		}
		seen[index] = true
	}
	return indices, nil
}
