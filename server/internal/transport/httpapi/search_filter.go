package httpapi

import (
	"encoding/json"
	"github.com/mental1104/immich/server/internal/domain"
	"math"
	"strconv"
)

// searchFilterSpec 固定字段类型、可空性和可用操作；未知筛选字段拒绝，未知子操作按原 Zod 对象丢弃。
type searchFilterSpec struct {
	kind           domain.SearchValueKind
	nullable, uuid bool
	operators      []string
	choices        []string
}

// structuredField 返回 field 的固定协议规则，不接受用户自定义类型、操作符或字段路径。
func structuredField(field string) (searchFilterSpec, bool) {
	comparison := []string{"eq", "ne", "lt", "lte", "gt", "gte", "in", "notIn"}
	stringOps := []string{"eq", "ne", "in", "notIn"}
	spec := searchFilterSpec{kind: domain.SearchText, operators: stringOps}
	switch field {
	case "id", "libraryId":
		spec.uuid = true
		spec.operators = []string{"eq", "ne"}
		spec.nullable = field == "libraryId"
	case "type":
		spec.choices = []string{"IMAGE", "VIDEO", "AUDIO", "OTHER"}
	case "visibility":
		spec.choices = []string{"timeline", "archive", "hidden", "locked"}
	case "city", "state", "country", "description", "originalFileName", "originalPath":
		spec.nullable = true
		spec.operators = append(append([]string{}, stringOps...), "like", "notLike", "startsWith", "endsWith")
	case "make", "model", "lensModel":
		spec.nullable = true
	case "encodedVideoPath":
	case "checksum":
		spec.kind = domain.SearchHash
	case "isFavorite", "isMotion", "isOffline", "isEncoded", "hasAlbums", "hasPeople", "hasTags", "isPanorama", "isPhoneVideo", "isScreenshot", "isNintendo3dsScreenshot", "isSwitchScreenshot", "isSteamScreenshot", "isDeltaScreenshot", "forkIphoneScreenshot", "forkIpadScreenshot", "forkLightroomResult", "forkAffinityResult", "forkPhotoVersionsOverThree":
		spec.kind = domain.SearchBoolean
		spec.operators = []string{"eq"}
	case "forkVersionCount":
		spec.kind = domain.SearchNumber
		spec.operators = []string{"gt"}
	case "forkGeo":
		spec.kind = domain.SearchNumber
		spec.operators = []string{"within"}
	case "forkPlacement":
		spec.operators = []string{"in"}
		spec.choices = []string{"topLeft", "topCenter", "topRight", "middleLeft", "center", "middleRight", "bottomLeft", "bottomCenter", "bottomRight", "transition", "axisLeft", "axisRight", "axisCenter", "axisOther", "axisLeftOn", "axisRightOn", "pointTL", "pointTR", "pointBL", "pointBR", "pointCenter", "pointOther", "pointExact", "pointNatural", "pointLeft", "pointRight", "pointUpper", "pointLower", "pointLow", "pointMid", "pointMidLow", "pointOutline", "farLeft", "farRight", "gold0", "gold1", "cross0", "cross1", "cross2", "cross3"}
		for i := range 100 {
			if i < 9 {
				spec.choices = append(spec.choices, "grid"+strconv.Itoa(i))
			}
			spec.choices = append(spec.choices, "heat"+strconv.Itoa(i))
		}
	case "forkShot":
		spec.operators = []string{"in"}
		spec.choices = []string{"full", "waist", "close", "staffage", "group", "environment", "figure", "multiple"}
	case "forkPixelSize":
		spec.operators = []string{"in"}
	case "resolution":
		spec.operators = []string{"eq"}
		spec.choices = []string{"720p", "1080p", "2k", "4k"}
	case "orientation":
		spec.operators = []string{"eq"}
		spec.choices = []string{"landscape", "portrait"}
	case "ocr":
		spec.operators = []string{"matches"}
	case "rating", "fileSizeInBytes", "iso", "fNumber", "focalLength", "exposureTime":
		spec.kind = domain.SearchNumber
		spec.operators = comparison
		spec.nullable = field == "rating"
	case "takenAt", "createdAt", "updatedAt", "trashedAt":
		spec.kind = domain.SearchDate
		spec.operators = comparison[:6]
		spec.nullable = field == "trashedAt"
	case "personIds", "tagIds", "albumIds":
		spec.kind = domain.SearchTexts
		spec.uuid = true
		spec.operators = []string{"any", "all", "none"}
	default:
		return spec, false
	}
	return spec, true
}

// parseSearchBranch 将 raw 转为具体条件；allowOr 仅允许根的 or 字段由调用方另行解析。
// 返回的分支不会持有原始 JSON，unknown 操作不能进入数据库适配器。
func parseSearchBranch(raw json.RawMessage, allowOr bool) (domain.SearchBranch, error) {
	var object map[string]json.RawMessage
	if json.Unmarshal(raw, &object) != nil || object == nil {
		return domain.SearchBranch{}, invalidBody()
	}
	result := domain.SearchBranch{}
	for field, value := range object {
		if field == "or" && allowOr {
			continue
		}
		if field == "forkGroups" && allowOr {
			operators, e := presetObject(value)
			if e != nil || len(operators) != 1 {
				return result, invalidBody()
			}
			groups, e := compilePresetGroups(operators["any"])
			if e != nil {
				return result, e
			}
			result.Conditions = append(result.Conditions, groups)
			continue
		}
		if !allowOr && (field == "forkPlacement" || field == "forkShot") {
			return result, invalidBody()
		}
		spec, ok := structuredField(field)
		if !ok {
			return result, invalidBody()
		}
		var operators map[string]json.RawMessage
		if json.Unmarshal(value, &operators) != nil || operators == nil {
			return result, invalidBody()
		}
		found := 0
		// 固定次序也用于目录文字选择，不能依赖 Go map 遍历顺序。
		for _, operator := range spec.operators {
			operand, exists := operators[operator]
			if !exists {
				continue
			}
			if field == "forkVersionCount" && (len(operators) != 1 || !validVersionCount(operand)) {
				return result, invalidBody()
			}
			if field == "forkPixelSize" && !validPixelSizes(operand) {
				return result, invalidBody()
			}
			parsed, e := parseSearchValue(operand, spec, operator)
			if e != nil {
				return result, e
			}
			result.Conditions = append(result.Conditions, domain.SearchCondition{Field: domain.SearchField(field), Operator: domain.SearchOperator(operator), Value: parsed})
			found++
		}
		if found == 0 {
			return result, invalidBody()
		}
	}
	if !allowOr && len(result.Conditions) == 0 {
		return result, invalidBody()
	}
	return result, nil
}

// parseSearchValue 按 spec/operator 解析 raw，返回类型明确的值或边界错误；null 不等价于缺失。
func parseSearchValue(raw json.RawMessage, spec searchFilterSpec, operator string) (domain.SearchValue, error) {
	result := domain.SearchValue{Kind: spec.kind}
	if string(raw) == "null" {
		if !spec.nullable || !oneOf(operator, "eq", "ne") {
			return result, invalidBody()
		}
		result.Null = true
		return result, nil
	}
	if operator == "within" {
		return parseGeoCircle(raw)
	}
	list := oneOf(operator, "in", "notIn", "any", "all", "none")
	if list {
		var items []json.RawMessage
		if json.Unmarshal(raw, &items) != nil || len(items) == 0 {
			return result, invalidBody()
		}
		if spec.kind == domain.SearchNumber {
			result.Kind = domain.SearchNumbers
		} else if spec.kind == domain.SearchHash {
			result.Kind = domain.SearchHashes
		} else {
			result.Kind = domain.SearchTexts
		}
		scalarSpec := spec
		if scalarSpec.kind == domain.SearchTexts {
			scalarSpec.kind = domain.SearchText
		}
		for _, item := range items {
			scalar, e := parseSearchValue(item, scalarSpec, "listItem")
			if e != nil {
				return result, e
			}
			switch result.Kind {
			case domain.SearchNumbers:
				result.Numbers = append(result.Numbers, scalar.Number)
			case domain.SearchHashes:
				result.Hashes = append(result.Hashes, scalar.Hash)
			default:
				result.Texts = append(result.Texts, scalar.Text)
			}
		}
		return result, nil
	}
	switch spec.kind {
	case domain.SearchNumber:
		if json.Unmarshal(raw, &result.Number) != nil || math.IsInf(result.Number, 0) || math.IsNaN(result.Number) {
			return result, invalidBody()
		}
	case domain.SearchBoolean:
		if json.Unmarshal(raw, &result.Flag) != nil {
			return result, invalidBody()
		}
	case domain.SearchDate:
		var value string
		if json.Unmarshal(raw, &value) != nil {
			return result, invalidBody()
		}
		date, e := parseSearchDate(value)
		if e != nil {
			return result, invalidBody()
		}
		result.Date = date
	default:
		if json.Unmarshal(raw, &result.Text) != nil {
			return result, invalidBody()
		}
		if spec.uuid && !validID(result.Text) {
			return result, invalidBody()
		}
		if len(spec.choices) > 0 && !oneOf(result.Text, spec.choices...) {
			return result, invalidBody()
		}
		if oneOf(operator, "like", "notLike", "startsWith", "endsWith", "matches") && result.Text == "" {
			return result, invalidBody()
		}
		if spec.kind == domain.SearchHash {
			result.Hash = legacyChecksum(result.Text)
		}
	}
	return result, nil
}

// parseStructuredSearch 验证 root 的形状互斥、筛选树和可选分页；游标内容在用例权限检查之后解析。
func parseStructuredSearch(root map[string]json.RawMessage) (domain.StructuredSearch, error) {
	result := domain.StructuredSearch{Size: 250, OrderField: "fileCreatedAt"}
	_, hasFilter := root["filter"]
	for field, raw := range root {
		switch field {
		case "forkAlbumBrowse":
			browse, err := parseAlbumBrowse(raw)
			if err != nil {
				return result, err
			}
			result.Browse = browse
		case "filter":
			branch, e := parseSearchBranch(raw, true)
			if e != nil {
				return result, e
			}
			if _, album := root["forkAlbumBrowse"]; album {
				normalizeAlbumDirectory(&branch)
			}
			result.Filter = branch
			var object map[string]json.RawMessage
			_ = json.Unmarshal(raw, &object)
			if branches, ok := object["or"]; ok {
				var values []json.RawMessage
				if json.Unmarshal(branches, &values) != nil || len(values) == 0 {
					return result, invalidBody()
				}
				for _, value := range values {
					item, e := parseSearchBranch(value, false)
					if e != nil {
						return result, e
					}
					result.Or = append(result.Or, item)
				}
			}
		case "orderBy":
			var order map[string]json.RawMessage
			if json.Unmarshal(raw, &order) != nil || order == nil {
				return result, invalidBody()
			}
			if value, ok := order["field"]; ok {
				if string(value) == "null" || json.Unmarshal(value, &result.OrderField) != nil || !oneOf(result.OrderField, "fileCreatedAt", "localDateTime", "fileSizeInBytes", "rating") {
					return result, invalidBody()
				}
			}
			if value, ok := order["direction"]; ok {
				var direction string
				if json.Unmarshal(value, &direction) != nil || !oneOf(direction, "asc", "desc") {
					return result, invalidBody()
				}
				result.Ascending = direction == "asc"
			}
		case "size", "page":
			var number float64
			if string(raw) == "null" || json.Unmarshal(raw, &number) != nil || number < 1 || number > 9007199254740991 || math.Trunc(number) != number {
				return result, invalidBody()
			}
			value := int64(number)
			if field == "size" {
				if value > 1000 {
					return result, invalidBody()
				}
				result.Size = value
			} else {
				if !hasFilter {
					return result, invalidBody()
				}
				result.Page = &value
			}
		case "cursor":
			var value string
			if json.Unmarshal(raw, &value) != nil || value == "" {
				return result, invalidBody()
			}
			result.Cursor = &value
		case "withExif", "withPeople", "withStacked":
			var value bool
			if string(raw) == "null" || json.Unmarshal(raw, &value) != nil {
				return result, invalidBody()
			}
			switch field {
			case "withExif":
				result.WithEXIF = value
			case "withPeople":
				result.WithPeople = value
			default:
				result.WithStacked = &value
			}
		default:
			// 其余已知平铺条件属于 deprecated 字段，不能与新形状混用；真正未知根字段原样忽略。
			if legacySearchField(field) {
				return result, invalidBody()
			}
		}
	}
	return result, nil
}

// legacySearchField 判断 field 是否为根级旧版字段；新形状只能与非弃用返回选项和带 filter 的 page 组合。
func legacySearchField(field string) bool {
	return oneOf(field, "libraryId", "type", "resolution", "isEncoded", "isFavorite", "isMotion", "isPanorama", "isPhoneVideo", "isScreenshot", "isDeltaScreenshot", "isSteamScreenshot", "isSwitchScreenshot", "isNintendo3dsScreenshot", "isOffline", "visibility", "createdBefore", "createdAfter", "updatedBefore", "updatedAfter", "trashedBefore", "trashedAfter", "takenBefore", "takenAfter", "city", "state", "country", "make", "model", "deviceModels", "lensModel", "isNotInAlbum", "isInAlbum", "orientation", "personIds", "tagIds", "albumIds", "rating", "ocr", "withDeleted", "id", "description", "checksum", "originalFileName", "originalPath", "previewPath", "thumbnailPath", "encodedVideoPath", "order")
}

// 按纬度、经度、半径（米）解析同一个圆，搜索和相簿保存共用边界。
func parseGeoCircle(raw json.RawMessage) (domain.SearchValue, error) {
	var p []*float64
	if json.Unmarshal(raw, &p) != nil || len(p) != 3 || p[0] == nil || p[1] == nil || p[2] == nil || math.Abs(*p[0]) > 90 || math.Abs(*p[1]) > 180 || *p[2] <= 0 || *p[2] > 20015115 {
		return domain.SearchValue{}, invalidBody()
	}
	return domain.SearchValue{Kind: domain.SearchNumbers, Numbers: []float64{*p[0], *p[1], *p[2]}}, nil
}
