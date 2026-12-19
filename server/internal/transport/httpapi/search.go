package httpapi

import (
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"github.com/mental1104/immich/server/internal/domain"
	"math"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf16"
)

// searchAssetResponse 省略搜索查询未加载的 owner/tags，不把详情关联混入原搜索 DTO。
type searchAssetResponse struct {
	assetResponse
	Owner *userResponse       `json:"owner,omitempty"`
	Tags  *[]albumTagResponse `json:"tags,omitempty"`
}

// searchBucketResponse 保留原搜索分页形状；total/count 均为本页数，albums 不装入目录分流的中间结果。
type searchBucketResponse struct {
	Total      int      `json:"total"`
	Count      int      `json:"count"`
	Items      []any    `json:"items"`
	Facets     []string `json:"facets"`
	NextPage   *string  `json:"nextPage,omitempty"`
	NextCursor *string  `json:"nextCursor,omitempty"`
}

// searchAssetsResponse 单独声明可为 null 的游标，不能因 omitempty 丢掉原响应字段。
type searchAssetsResponse struct {
	searchBucketResponse
	NextPage   *string `json:"nextPage"`
	NextCursor *string `json:"nextCursor"`
}

// searchMetadata 验证 r 的旧版或结构化搜索条件，为 actor 查询真实资产并向 w 返回对应分页 DTO。
func (s *Server) searchMetadata(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	var raw map[string]json.RawMessage
	if e := decode(r, &raw); e != nil {
		return e
	}
	if _, browsing := raw["forkAlbumBrowse"]; raw == nil || (browsing && actor.SharedLink != nil) {
		return invalidBody()
	}
	for _, key := range []string{"filter", "orderBy", "cursor"} {
		if _, ok := raw[key]; ok {
			return s.searchStructured(w, r, actor, raw)
		}
	}
	query, e := parseLegacyMetadata(raw)
	if e != nil {
		return e
	}
	result, e := s.search.Metadata(r.Context(), actor, query)
	if e != nil {
		return e
	}
	items := make([]any, 0, len(result.Items))
	for _, row := range result.Items {
		items = append(items, searchItemDTO(row, actor))
	}
	var next *string
	if result.HasNext {
		value := strconv.FormatInt(query.Page+1, 10)
		next = &value
	}
	writeJSON(w, 200, struct {
		Albums searchBucketResponse `json:"albums"`
		Assets searchAssetsResponse `json:"assets"`
	}{Albums: searchBucketResponse{Items: []any{}, Facets: []string{}}, Assets: searchAssetsResponse{searchBucketResponse: searchBucketResponse{Total: len(items), Count: len(items), Items: items, Facets: []string{}}, NextPage: next}})
	return nil
}

func parseAlbumBrowse(raw json.RawMessage) (domain.AlbumBrowse, error) {
	var input struct {
		ShuffleSeed *uint32
		Order       string
		Ratings     *string `json:"ratings"`
		Media       string  `json:"media"`
		Favorites   bool    `json:"favorites"`
	}
	if queueJSONType(raw) != "object" || json.Unmarshal(raw, &input) != nil || !oneOf(input.Media, "", "IMAGE", "VIDEO") {
		return domain.AlbumBrowse{}, invalidBody()
	}
	if !oneOf(input.Order, "", "latest", "oldest", "random") || (input.Order == "random") != (input.ShuffleSeed != nil) {
		return domain.AlbumBrowse{}, invalidBody()
	}
	browse := domain.AlbumBrowse{Active: true, Order: input.Order, ShuffleSeed: input.ShuffleSeed, Media: input.Media, Favorites: input.Favorites}
	if input.Ratings != nil {
		ratings, err := parseRatings(*input.Ratings)
		if err != nil {
			return domain.AlbumBrowse{}, err
		}
		browse.Ratings = ratings
	}
	return browse, nil
}

// parseLegacyMetadata 把已按端点 schema 过滤的 raw 转为旧版条件；不执行目录分流、授权或数据库查询。
func parseLegacyMetadata(raw map[string]json.RawMessage) (domain.MetadataSearch, error) {
	query := domain.MetadataSearch{Size: 250, Page: 1}
	for field, value := range raw {
		term := domain.SearchTerm{Field: domain.SearchField(field)}
		isNull := string(value) == "null"
		switch field {
		case "forkAlbumBrowse":
			browse, err := parseAlbumBrowse(value)
			if err != nil {
				return query, err
			}
			query.Browse = browse
		case "withDeleted", "withExif", "withPeople", "withStacked", "isEncoded", "isFavorite", "isMotion", "isPanorama", "isPhoneVideo", "isScreenshot", "isDeltaScreenshot", "isSteamScreenshot", "isSwitchScreenshot", "isNintendo3dsScreenshot", "isOffline", "isNotInAlbum", "isInAlbum":
			if isNull || json.Unmarshal(value, &term.Flag) != nil {
				return domain.MetadataSearch{}, invalidBody()
			}
			switch field {
			case "withDeleted":
				query.WithDeleted = term.Flag
			case "withExif":
				query.WithEXIF = term.Flag
			case "withPeople":
				query.WithPeople = term.Flag
			case "withStacked":
				flag := term.Flag
				query.WithStacked = &flag
			default:
				query.Terms = append(query.Terms, term)
			}
		case "size", "page", "rating":
			if field == "rating" && isNull {
				term.Null = true
				query.Terms = append(query.Terms, term)
				continue
			}
			// Zod 的整数检查发生在 JSON number 解码后，因此 1.0/1e0 同样是有效整数。
			var number float64
			if isNull || json.Unmarshal(value, &number) != nil || math.Trunc(number) != number || math.Abs(number) > 9007199254740991 {
				return domain.MetadataSearch{}, invalidBody()
			}
			term.Number = int64(number)
			switch field {
			case "size":
				if term.Number < 1 || term.Number > 1000 {
					return domain.MetadataSearch{}, invalidBody()
				}
				query.Size = term.Number
			case "page":
				if term.Number < 1 || term.Number > 9007199254740991 {
					return domain.MetadataSearch{}, invalidBody()
				}
				query.Page = term.Number
			default:
				if term.Number < 1 || term.Number > 5 {
					return domain.MetadataSearch{}, invalidBody()
				}
				query.Terms = append(query.Terms, term)
			}
		case "albumIds", "tagIds", "personIds", "deviceModels":
			if field == "tagIds" && isNull {
				term.Null = true
				query.Terms = append(query.Terms, term)
				continue
			}
			if isNull || json.Unmarshal(value, &term.Values) != nil {
				return domain.MetadataSearch{}, invalidBody()
			}
			if field == "deviceModels" && (len(term.Values) < 1 || len(term.Values) > 50) {
				return domain.MetadataSearch{}, invalidBody()
			}
			for _, id := range term.Values {
				if (field != "deviceModels" && !validID(id)) || (field == "deviceModels" && id == "") {
					return domain.MetadataSearch{}, invalidBody()
				}
			}
			if field == "albumIds" {
				query.AlbumIDs = term.Values
			} else {
				query.Terms = append(query.Terms, term)
			}
		case "createdBefore", "createdAfter", "updatedBefore", "updatedAfter", "trashedBefore", "trashedAfter", "takenBefore", "takenAfter":
			if isNull || json.Unmarshal(value, &term.Text) != nil {
				return domain.MetadataSearch{}, invalidBody()
			}
			date, e := parseSearchDate(term.Text)
			if e != nil {
				return domain.MetadataSearch{}, invalidBody()
			}
			term.Date = date
			query.Terms = append(query.Terms, term)
		case "city", "state", "country", "make", "model", "lensModel", "libraryId":
			if isNull {
				term.Null = true
			} else if json.Unmarshal(value, &term.Text) != nil {
				return domain.MetadataSearch{}, invalidBody()
			}
			if field == "libraryId" && !term.Null && !validID(term.Text) {
				return domain.MetadataSearch{}, invalidBody()
			}
			query.Terms = append(query.Terms, term)
		case "id", "type", "visibility", "resolution", "orientation", "description", "originalFileName", "originalPath", "ocr", "checksum", "encodedVideoPath", "previewPath", "thumbnailPath", "order":
			if isNull || json.Unmarshal(value, &term.Text) != nil {
				return domain.MetadataSearch{}, invalidBody()
			}
			switch field {
			case "id":
				if !validID(term.Text) {
					return domain.MetadataSearch{}, invalidBody()
				}
			case "type":
				if !oneOf(term.Text, "IMAGE", "VIDEO", "AUDIO", "OTHER") {
					return domain.MetadataSearch{}, invalidBody()
				}
			case "visibility":
				if !oneOf(term.Text, "timeline", "archive", "hidden", "locked") {
					return domain.MetadataSearch{}, invalidBody()
				}
				query.Visibility = term.Text
				continue
			case "resolution":
				if !oneOf(term.Text, "720p", "1080p", "2k", "4k") {
					return domain.MetadataSearch{}, invalidBody()
				}
			case "orientation":
				if !oneOf(term.Text, "landscape", "portrait") {
					return domain.MetadataSearch{}, invalidBody()
				}
			case "order":
				if !oneOf(term.Text, "asc", "desc") {
					return domain.MetadataSearch{}, invalidBody()
				}
				query.Ascending = term.Text == "asc"
				continue
			case "description", "originalFileName":
				term.Text = strings.TrimSpace(term.Text)
			case "checksum":
				term.Bytes = legacyChecksum(term.Text)
			}
			query.Terms = append(query.Terms, term)
		// 原 Zod 根对象会丢弃未知字段；查询构造器也不会看这些未声明字段。
		default:
			continue
		}
	}
	if query.Page-1 > 9007199254740991/query.Size {
		return domain.MetadataSearch{}, invalidBody()
	}
	for _, term := range query.Terms {
		if term.Field == "trashedBefore" || term.Field == "trashedAfter" || (term.Field == "isOffline" && term.Flag) {
			query.WithDeleted = true
		}
	}
	return query, nil
}

// legacyChecksum 沿用 Node Buffer.from 的长度判断及容错前缀规则，value 是验证后的字符串，返回解码字节。
func legacyChecksum(value string) []byte {
	if len(utf16.Encode([]rune(value))) == 28 {
		return nodeChecksumBase64(value)
	}
	result := []byte{}
	for i := 0; i+1 < len(value); i += 2 {
		pair, e := hex.DecodeString(value[i : i+2])
		if e != nil {
			break
		}
		result = append(result, pair...)
	}
	return result
}

// oneOf 判断 value 是否属于允许的 values，防止把任意文本当枚举或 SQL 排序字段。
func oneOf(value string, values ...string) bool {
	for _, candidate := range values {
		if value == candidate {
			return true
		}
	}
	return false
}

// searchStructured 校验 raw 的新形状，按 actor 权限执行查询并向 w 返回原 page/cursor 分页字段。
func (s *Server) searchStructured(w http.ResponseWriter, r *http.Request, actor domain.Actor, raw map[string]json.RawMessage) error {
	query, e := parseStructuredSearch(raw)
	if e != nil {
		return e
	}
	result, e := s.search.Structured(r.Context(), actor, query)
	if e != nil {
		return e
	}
	items := make([]any, 0, len(result.Items))
	for _, row := range result.Items {
		items = append(items, searchItemDTO(row, actor))
	}
	var nextPage, nextCursor *string
	if result.HasNext {
		if query.Page != nil {
			value := strconv.FormatInt(*query.Page+1, 10)
			nextPage = &value
		} else {
			value := base64.RawURLEncoding.EncodeToString([]byte("{\"offset\":" + strconv.FormatInt(result.Offset+query.Size, 10) + "}"))
			nextCursor = &value
		}
	}
	writeJSON(w, 200, struct {
		Albums searchBucketResponse `json:"albums"`
		Assets searchAssetsResponse `json:"assets"`
	}{Albums: searchBucketResponse{Items: []any{}, Facets: []string{}}, Assets: searchAssetsResponse{searchBucketResponse: searchBucketResponse{Total: len(items), Count: len(items), Items: items, Facets: []string{}}, NextPage: nextPage, NextCursor: nextCursor}})
	return nil
}

// nodeChecksumBase64 将 value 按原 Buffer.from(base64) 容错规则解码：接受两套字母表、忽略非法字符与缺失 padding。
// 返回实际完整字节；损坏尾部的单字符不产生额外字节，不能因 Go 解码器报错而丢掉整个有效内容。
func nodeChecksumBase64(value string) []byte {
	var normalized strings.Builder
	for _, char := range value {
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
	encoded := normalized.String()
	if len(encoded)%4 == 1 {
		encoded = encoded[:len(encoded)-1]
	}
	result, _ := base64.RawStdEncoding.DecodeString(encoded)
	if result == nil {
		return []byte{}
	}
	return result
}

// searchItemDTO 按 actor 映射 row 的搜索形状；分享关闭元数据时使用原精简 DTO，人物始终为空，不增加 owner/tags。
func searchItemDTO(row domain.AssetDetail, actor domain.Actor) any {
	dto := assetDTO(row, actor)
	if actor.SharedLink != nil {
		if !actor.SharedLink.ShowMetadata {
			return sanitizedAsset(dto)
		}
		dto.People = []assetPersonResponse{}
		dto.Tasks = nil
	}
	return searchAssetResponse{assetResponse: dto}
}
