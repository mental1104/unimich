package application

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"math"
	"strings"
	"time"
)

// Structured 在 ctx 下先解析 actor 的目录与权限范围，再解析分页并查询真实资产。
// query 的条件切片复制后修改，调用方保留原筛选，绝不把共享相簿权限推广到普通 OR 分支。
func (s *Search) Structured(ctx context.Context, actor domain.Actor, query domain.StructuredSearch) (domain.SearchPage, error) {
	query.Filter.Conditions = append([]domain.SearchCondition{}, query.Filter.Conditions...)
	// 只检查顶层 albumIds 是否存在，none 也会阻止目录文字分流，与原服务一致。
	hasAlbums := false
	for _, condition := range query.Filter.Conditions {
		if condition.Field == "albumIds" {
			hasAlbums = true
		}
	}
	if actor.SharedLink == nil && !hasAlbums {
		index := -1
		for _, field := range []domain.SearchField{"description", "originalFileName", "originalPath", "ocr"} {
			operators := []domain.SearchOperator{"like", "eq"}
			if field == "ocr" {
				operators = []domain.SearchOperator{"matches"}
			}
			for _, operator := range operators {
				for i, condition := range query.Filter.Conditions {
					if condition.Field == field && condition.Operator == operator && !condition.Value.Null && condition.Value.Text != "" {
						index = i
						break
					}
				}
				if index >= 0 {
					break
				}
			}
			if index >= 0 {
				break
			}
		}
		if index >= 0 {
			text := query.Filter.Conditions[index].Value.Text
			ids, e := s.store.SearchAlbumText(ctx, actor.User.ID, text)
			if e != nil {
				return domain.SearchPage{}, e
			}
			if len(ids) > 0 {
				query.Seed = actor.User.ID + ":" + text
				query.Filter.Conditions = append(query.Filter.Conditions[:index], query.Filter.Conditions[index+1:]...)
				query.Filter.Conditions = append(query.Filter.Conditions, domain.SearchCondition{Field: "albumIds", Operator: "any", Value: domain.SearchValue{Kind: domain.SearchTexts, Texts: ids}})
			}
		}
	}
	query, e := s.structuredScope(ctx, actor, query)
	if e != nil {
		return domain.SearchPage{}, e
	}
	if query.Page != nil {
		// 源接口指定 page 时不解码 cursor；避免改变两个参数同时出现时的优先顺序。
		if *query.Page-1 > 9007199254740991/query.Size {
			return domain.SearchPage{}, fault(domain.Invalid, "Validation failed")
		}
		query.Offset = (*query.Page - 1) * query.Size
	} else if query.Cursor != nil {
		offset, e := decodeSearchOffset(*query.Cursor)
		if e != nil {
			return domain.SearchPage{}, e
		}
		query.Offset = offset
	}
	if actor.SharedLink != nil {
		query.WithPeople = false
	}
	result, e := s.store.SearchStructured(ctx, actor.User.ID, query)
	result.Offset = query.Offset
	return result, e
}

// structuredScope 在 ctx 下验证 actor 的锁定与所有相册条件，返回复制后的策略筛选；不做目录文字改写。
func (s *Search) structuredScope(ctx context.Context, actor domain.Actor, query domain.StructuredSearch) (domain.StructuredSearch, error) {
	query.Filter.Conditions = append([]domain.SearchCondition{}, query.Filter.Conditions...)
	elevated := actor.Session != nil && actor.Session.PINExpiresAt != nil && actor.Session.PINExpiresAt.After(time.Now())
	if !elevated {
		deciding := query.Filter.Conditions
		topVisibility := false
		for _, condition := range deciding {
			if condition.Field == "visibility" {
				topVisibility = true
				break
			}
		}
		if !topVisibility {
			for _, branch := range query.Or {
				if matchesLocked(branch) {
					return domain.StructuredSearch{}, fault(domain.Unauthenticated, "Elevated permission is required")
				}
			}
			query.Filter.Conditions = append(query.Filter.Conditions, domain.SearchCondition{Field: "visibility", Operator: "ne", Value: domain.SearchValue{Kind: domain.SearchText, Text: "locked"}})
		} else if matchesLocked(query.Filter) {
			return domain.StructuredSearch{}, fault(domain.Unauthenticated, "Elevated permission is required")
		}
	}
	// 源策略先处理 locked，再检查所有匹配路径是否有正向相簿约束；none 不能提供匿名搜索范围。
	if actor.SharedLink != nil && !sharedSearchConfined(query) {
		return domain.StructuredSearch{}, fault(domain.Invalid, "Shared link access is only allowed in combination with an albumIds filter")
	}
	seen := map[string]bool{}
	for _, branch := range append([]domain.SearchBranch{query.Filter}, query.Or...) {
		for _, condition := range branch.Conditions {
			if condition.Field != "albumIds" {
				continue
			}
			for _, id := range condition.Value.Texts {
				if seen[id] {
					continue
				}
				seen[id] = true
				allowed, e := s.canReadSearchAlbum(ctx, actor, id)
				if e != nil {
					return domain.StructuredSearch{}, e
				}
				if !allowed {
					return domain.StructuredSearch{}, fault(domain.Invalid, "Not found or no album.read access")
				}
			}
		}
	}
	return query, nil
}

// matchesLocked 判断 branch 中所有 visibility 操作是否可同时匹配 locked；未声明 visibility 时返回 false。
func matchesLocked(branch domain.SearchBranch) bool {
	found := false
	for _, condition := range branch.Conditions {
		if condition.Field != "visibility" {
			continue
		}
		found = true
		contains := false
		for _, value := range condition.Value.Texts {
			if value == "locked" {
				contains = true
			}
		}
		switch condition.Operator {
		case "eq":
			if condition.Value.Text != "locked" {
				return false
			}
		case "ne":
			if condition.Value.Text == "locked" {
				return false
			}
		case "in":
			if !contains {
				return false
			}
		case "notIn":
			if contains {
				return false
			}
		}
	}
	return found
}

// decodeSearchOffset 解码 cursor 的既有 base64url JSON 偏移；格式错误返回固定业务错误，不记录输入。
// Node Buffer 的 base64 解码容忍空白、URL/标准字母表及省略 padding，故先归一化允许字符。
func decodeSearchOffset(cursor string) (int64, error) {
	invalid := fault(domain.Invalid, "Invalid cursor")
	var normalized strings.Builder
	for _, char := range cursor {
		if char == '=' {
			break
		}
		switch {
		case char == '-':
			normalized.WriteByte('+')
		case char == '_':
			normalized.WriteByte('/')
		case char >= 'A' && char <= 'Z' || char >= 'a' && char <= 'z' || char >= '0' && char <= '9' || char == '+' || char == '/':
			normalized.WriteRune(char)
		}
	}
	value := normalized.String()
	if len(value)%4 == 1 {
		value = value[:len(value)-1]
	}
	bytes, e := base64.RawStdEncoding.DecodeString(value)
	if e != nil {
		return 0, invalid
	}
	var body map[string]json.RawMessage
	if json.Unmarshal(bytes, &body) != nil || body == nil {
		return 0, invalid
	}
	raw, exists := body["offset"]
	if !exists || string(raw) == "null" {
		return 0, invalid
	}
	var offset float64
	if json.Unmarshal(raw, &offset) != nil || offset < 0 || offset > 9007199254740991 || math.Trunc(offset) != offset {
		return 0, invalid
	}
	return int64(offset), nil
}

// sharedSearchConfined 判断 query 是否在根部或每条 OR 分支都有 any/all 相簿约束，保持原 isFullyAlbumConfined。
func sharedSearchConfined(query domain.StructuredSearch) bool {
	if searchBranchConfined(query.Filter) {
		return true
	}
	if len(query.Or) == 0 {
		return false
	}
	for _, branch := range query.Or {
		if !searchBranchConfined(branch) {
			return false
		}
	}
	return true
}

// searchBranchConfined 仅判定 branch 是否声明正向相簿条件；ID 值与非空列表已由 DTO 验证。
func searchBranchConfined(branch domain.SearchBranch) bool {
	for _, condition := range branch.Conditions {
		if condition.Field == "albumIds" && (condition.Operator == "any" || condition.Operator == "all") {
			return true
		}
	}
	return false
}
