package application

import (
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"math"
	"regexp"
	"strconv"
	"strings"
)

// smartHasField 判断原筛选中是否显式提供 field；none/空数组同样阻止相册文字启发式。
func smartHasField(branch domain.SearchBranch, field domain.SearchField) bool {
	for _, condition := range branch.Conditions {
		if condition.Field == field {
			return true
		}
	}
	return false
}

// replaceSmartCondition 复制 branch 后设置 field；replace=true 替换整个字段节点，false 只在字段不存在时补默认值。
func replaceSmartCondition(branch domain.SearchBranch, condition domain.SearchCondition, replace bool) domain.SearchBranch {
	out := domain.SearchBranch{Conditions: append([]domain.SearchCondition{}, branch.Conditions...)}
	if !replace && smartHasField(out, condition.Field) {
		return out
	}
	if replace {
		kept := out.Conditions[:0]
		for _, value := range out.Conditions {
			if value.Field != condition.Field {
				kept = append(kept, value)
			}
		}
		out.Conditions = kept
	}
	out.Conditions = append(out.Conditions, condition)
	return out
}

// smartTerm 返回已验证旧形状的 field；未提供与显式 null 分开，调用方不修改返回值内切片。
func smartTerm(q domain.MetadataSearch, field domain.SearchField) (domain.SearchTerm, bool) {
	for _, term := range q.Terms {
		if term.Field == field {
			return term, true
		}
	}
	return domain.SearchTerm{}, false
}

// smartFilter 复现原 buildSmartSearchFilter 的有限平铺转换，不能擅自把原来被忽略的平铺字段引入中文/EXIF 分支。
func smartFilter(q domain.SmartSearchRequest) domain.StructuredSearch {
	if q.IsStructured {
		out := q.Structured
		out.Filter.Conditions = append([]domain.SearchCondition{}, out.Filter.Conditions...)
		out.Or = append([]domain.SearchBranch{}, out.Or...)
		return out
	}
	out := domain.StructuredSearch{Size: q.Legacy.Size, Page: q.LegacyPage, WithEXIF: q.Legacy.WithEXIF, OrderField: "fileCreatedAt"}
	// add 只向本次新值附加固定字段条件，保留原对象的未提供/null 区别。
	add := func(field domain.SearchField, operator domain.SearchOperator, value domain.SearchValue) {
		out.Filter.Conditions = append(out.Filter.Conditions, domain.SearchCondition{Field: field, Operator: operator, Value: value})
	}
	after, hasAfter := smartTerm(q.Legacy, "trashedAfter")
	before, hasBefore := smartTerm(q.Legacy, "trashedBefore")
	offline, hasOffline := smartTerm(q.Legacy, "isOffline")
	if hasAfter || hasBefore {
		if hasAfter {
			add("trashedAt", "gte", domain.SearchValue{Kind: domain.SearchDate, Date: after.Date})
		}
		if hasBefore {
			add("trashedAt", "lte", domain.SearchValue{Kind: domain.SearchDate, Date: before.Date})
		}
	} else if !q.Legacy.WithDeleted && !offline.Flag {
		add("trashedAt", "eq", domain.SearchValue{Kind: domain.SearchDate, Null: true})
	}
	if hasOffline {
		add("isOffline", "eq", domain.SearchValue{Kind: domain.SearchBoolean, Flag: offline.Flag})
	}
	if q.Legacy.Visibility != "" {
		add("visibility", "eq", domain.SearchValue{Kind: domain.SearchText, Text: q.Legacy.Visibility})
	}
	for _, field := range []domain.SearchField{"type", "city", "state", "country", "make", "model", "lensModel"} {
		if term, ok := smartTerm(q.Legacy, field); ok && (field == "lensModel" || !term.Null && term.Text != "") {
			add(field, "eq", domain.SearchValue{Kind: domain.SearchText, Text: term.Text, Null: term.Null})
		}
	}
	if term, ok := smartTerm(q.Legacy, "isFavorite"); ok {
		add("isFavorite", "eq", domain.SearchValue{Kind: domain.SearchBoolean, Flag: term.Flag})
	}
	if term, ok := smartTerm(q.Legacy, "isNotInAlbum"); ok && term.Flag {
		add("hasAlbums", "eq", domain.SearchValue{Kind: domain.SearchBoolean, Flag: false})
	}
	if term, ok := smartTerm(q.Legacy, "rating"); ok {
		add("rating", "eq", domain.SearchValue{Kind: domain.SearchNumber, Null: term.Null, Number: float64(term.Number)})
	}
	for _, pair := range []struct {
		old      domain.SearchField
		operator domain.SearchOperator
	}{{"takenAfter", "gte"}, {"takenBefore", "lte"}} {
		if term, ok := smartTerm(q.Legacy, pair.old); ok {
			add("takenAt", pair.operator, domain.SearchValue{Kind: domain.SearchDate, Date: term.Date})
		}
	}
	for _, field := range []domain.SearchField{"personIds", "tagIds"} {
		if term, ok := smartTerm(q.Legacy, field); ok && len(term.Values) > 0 {
			add(field, "any", domain.SearchValue{Kind: domain.SearchTexts, Texts: append([]string{}, term.Values...)})
		}
	}
	return out
}

// smartTrim 保留原 JS trim 集合，不把 Go 额外识别的 U+0085 误裁掉。
func smartTrim(text string) string {
	return strings.Trim(text, "\u0009\u000a\u000b\u000c\u000d \u00a0\u1680\u2000\u2001\u2002\u2003\u2004\u2005\u2006\u2007\u2008\u2009\u200a\u2028\u2029\u202f\u205f\u3000\ufeff")
}

// applySmartExif 提取原四种数值描述；只有实际提取后才将旧平铺转换为结构化形状，分母零保持原文。
func applySmartExif(q domain.SmartSearchRequest) domain.SmartSearchRequest {
	if !smartTruthy(q.Query) {
		return q
	}
	text := *q.Query
	filter := smartFilter(q)
	found := false
	for _, dimension := range []struct {
		aliases string
		field   domain.SearchField
		unit    string
	}{{"ISO|感光度", "iso", ""}, {"光圈|f[- ]?number|f值", "fNumber", ""}, {"焦段|焦距|focal[- ]?length", "focalLength", "(?:mm|毫米)"}, {"快门速度|快门|shutter", "exposureTime", "(?:s|秒)"}} {
		expression := `(?i)(?:` + dimension.aliases + `)\s*(大于等于|小于等于|大于|小于|等于|>=|<=|>|<|=|≥|≤)\s*(\d+(?:\.\d+)?(?:\s*/\s*\d+(?:\.\d+)?)?)(?:\s*` + dimension.unit + `)?`
		pattern := regexp.MustCompile(strings.ReplaceAll(expression, `\s`, `[\t\n\v\f\r \p{Zs}\x{2028}\x{2029}\x{feff}]`))
		// 每次替换只覆盖同字段/同操作，不抹掉用户已提供的其他比较条件。
		text = pattern.ReplaceAllStringFunc(text, func(match string) string {
			parts := pattern.FindStringSubmatch(match)
			numbers := strings.Split(parts[2], "/")
			value, e := strconv.ParseFloat(smartTrim(numbers[0]), 64)
			if e != nil {
				return match
			}
			if len(numbers) == 2 {
				denominator, e := strconv.ParseFloat(smartTrim(numbers[1]), 64)
				if e != nil || denominator == 0 {
					return match
				}
				value /= denominator
			}
			if math.IsNaN(value) || math.IsInf(value, 0) {
				return match
			}
			operator := map[string]domain.SearchOperator{">": "gt", "大于": "gt", ">=": "gte", "≥": "gte", "大于等于": "gte", "<": "lt", "小于": "lt", "<=": "lte", "≤": "lte", "小于等于": "lte", "=": "eq", "等于": "eq"}[parts[1]]
			condition := domain.SearchCondition{Field: dimension.field, Operator: operator, Value: domain.SearchValue{Kind: domain.SearchNumber, Number: value}}
			replaced := false
			for index, old := range filter.Filter.Conditions {
				if old.Field == condition.Field && old.Operator == condition.Operator {
					filter.Filter.Conditions[index] = condition
					replaced = true
					break
				}
			}
			if !replaced {
				filter.Filter.Conditions = append(filter.Filter.Conditions, condition)
			}
			found = true
			return " "
		})
	}
	text = smartTrim(text)
	if text == "" {
		q.Query = nil
	} else {
		q.Query = &text
	}
	if found {
		q.IsStructured = true
		q.Structured = filter
	}
	return q
}
