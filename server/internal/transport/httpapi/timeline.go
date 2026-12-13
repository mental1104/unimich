package httpapi

import (
	"encoding/json"
	"github.com/go-chi/chi/v5"
	"github.com/mental1104/immich/server/internal/domain"
	"math"
	"net/http"
	"strconv"
	"strings"
)

// timelineRoutes 注册两个原月分桶接口，分享范围由应用逐项检查而不是继承 owner 全库。
func (s *Server) timelineRoutes(r chi.Router) {
	s.route(r, "POST", "/api/fork/timeline/buckets", "asset.read", false, s.timelineBuckets)
	s.route(r, "POST", "/api/fork/timeline/bucket", "asset.read", false, s.timelineBucket)
	s.route(r, "GET", "/api/timeline/buckets", "asset.read", false, s.timelineBuckets)
	s.route(r, "GET", "/api/timeline/bucket", "asset.read", false, s.timelineBucket)
}

// timelineNumber 把 text 按原 bbox 的 Number 常见转换为有限数；空串为 0，非法或无限值拒绝。
func timelineNumber(text string) (float64, error) {
	v := strings.TrimSpace(text)
	if v == "" {
		return 0, nil
	}
	var n float64
	var e error
	if strings.HasPrefix(strings.ToLower(v), "0x") || strings.HasPrefix(strings.ToLower(v), "0o") || strings.HasPrefix(strings.ToLower(v), "0b") {
		var value uint64
		value, e = strconv.ParseUint(v, 0, 64)
		n = float64(value)
	} else {
		n, e = strconv.ParseFloat(v, 64)
	}
	if e != nil || math.IsNaN(n) || math.IsInf(n, 0) {
		return 0, invalidBody()
	}
	return n, nil
}

// 所有浏览入口使用相同编码，0 表示未评级。重复参数或重复星级一律拒绝。
func parseRatingsQuery(r *http.Request) ([]int32, error) {
	values, ok := r.URL.Query()["ratings"]
	if !ok {
		return nil, nil
	}
	if len(values) != 1 {
		return nil, invalidBody()
	}
	return parseRatings(values[0])
}

func parseRatings(value string) ([]int32, error) {
	if len(value) > 11 {
		return nil, invalidBody()
	}
	var seen [6]bool
	var result []int32
	for _, part := range strings.Split(value, ",") {
		if len(part) != 1 || part[0] < '0' || part[0] > '5' {
			return nil, invalidBody()
		}
		n := part[0] - '0'
		if seen[n] {
			return nil, invalidBody()
		}
		seen[n] = true
		result = append(result, int32(n))
	}
	return result, nil
}

// timelineQuery 校验 r 的已知参数；detail 要求 timeBucket 为字符串，格式保留原 SQL 解析行为。
func timelineQuery(r *http.Request, detail bool) (domain.TimelineQuery, string, error) {
	q := r.URL.Query()
	result := domain.TimelineQuery{}
	bucket := ""
	ratings, err := parseRatingsQuery(r)
	if err != nil || (len(ratings) > 0 && q.Has("albumRatings")) {
		return result, bucket, invalidBody()
	}
	result.Ratings = ratings
	for _, name := range []string{"userId", "albumId", "albumLike", "albumRatings", "assetType", "personId", "tagId", "isFavorite", "isTrashed", "withStacked", "withPartners", "order", "orderBy", "visibility", "withCoordinates", "key", "slug", "bbox", "timeBucket"} {
		if name == "timeBucket" && !detail {
			continue
		}
		values, exists := q[name]
		if !exists {
			if name == "timeBucket" && detail {
				return result, bucket, invalidBody()
			}
			continue
		}
		if len(values) != 1 {
			return result, bucket, invalidBody()
		}
		value := values[0]
		switch name {
		case "userId", "albumId", "personId", "tagId":
			if !validID(value) {
				return result, bucket, invalidBody()
			}
			switch name {
			case "userId":
				result.UserID = value
			case "albumId":
				result.AlbumID = value
			case "personId":
				result.PersonID = value
			case "tagId":
				result.TagID = value
			}
		case "albumRatings":
			ratings, err := parseRatings(value)
			if err != nil {
				return result, bucket, err
			}
			result.AlbumRatings = ratings
		case "albumLike":
			if value != "mine" && value != "any" {
				return result, bucket, invalidBody()
			}
			result.AlbumLike = value
		case "assetType":
			if value != "IMAGE" && value != "VIDEO" && value != "AUDIO" && value != "OTHER" {
				return result, bucket, invalidBody()
			}
			result.AssetType = value
		case "visibility":
			if value != "archive" && value != "timeline" && value != "hidden" && value != "locked" {
				return result, bucket, invalidBody()
			}
			result.Visibility = value
		case "order":
			if value != "asc" && value != "desc" {
				return result, bucket, invalidBody()
			}
			result.Order = value
		case "orderBy":
			if value != "takenAt" && value != "createdAt" {
				return result, bucket, invalidBody()
			}
			result.OrderBy = value
		case "isFavorite", "isTrashed", "withStacked", "withPartners", "withCoordinates":
			if value != "true" && value != "false" {
				return result, bucket, invalidBody()
			}
			flag := value == "true"
			switch name {
			case "isFavorite":
				result.Favorite = &flag
			case "isTrashed":
				result.Trashed = flag
			case "withStacked":
				result.Stacked = flag
			case "withPartners":
				result.Partners = flag
			case "withCoordinates":
				result.Coordinates = flag
			}
		case "bbox":
			parts := strings.Split(value, ",")
			if len(parts) != 4 {
				return result, bucket, invalidBody()
			}
			numbers := [4]float64{}
			for i, p := range parts {
				n, e := timelineNumber(p)
				if e != nil {
					return result, bucket, e
				}
				numbers[i] = n
			}
			west, south, east, north := numbers[0], numbers[1], numbers[2], numbers[3]
			if west < -180 || west > 180 || east < -180 || east > 180 || south < -90 || south > 90 || north < -90 || north > 90 || north < south {
				return result, bucket, invalidBody()
			}
			result.Box = &domain.TimelineBox{West: west, South: south, East: east, North: north}
		case "timeBucket":
			bucket = value
		}
	}
	if r.Method == http.MethodPost {
		var raw json.RawMessage
		if result.Trashed || decode(r, &raw) != nil {
			return result, bucket, invalidBody()
		}
		if detail && bucket == "random" {
			var selection struct {
				SelectedIDs []string
				ForkShuffle json.RawMessage
			}
			if json.Unmarshal(raw, &selection) != nil || queueJSONType(raw) != "object" || (result.Box == nil && result.PersonID == "" && result.AlbumID == "") {
				return result, bucket, invalidBody()
			}
			if result.Box != nil {
				if len(selection.SelectedIDs) == 0 || len(selection.SelectedIDs) > 1000 {
					return result, bucket, invalidBody()
				}
				for _, id := range selection.SelectedIDs {
					if !validID(id) {
						return result, bucket, invalidBody()
					}
				}
			} else if selection.SelectedIDs != nil {
				return result, bucket, invalidBody()
			}
			result.Shuffle, err = parseShuffleCursor(selection.ForkShuffle)
			if err != nil {
				return result, bucket, err
			}
			result.Random = true
			result.SelectedIDs = selection.SelectedIDs
		}
		if result.AlbumID != "" {
			if !result.Random {
				return result, bucket, invalidBody()
			}
			return result, bucket, nil
		}
		result.Exclusions, err = parseTimelineExclusions(raw)
	}
	return result, bucket, err
}

// timelineBuckets 向 w 返回 actor/r 已授权月桶列表；查询错误由统一 HTTP 错误层处理。
func (s *Server) timelineBuckets(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	if actor.SharedLink != nil && r.Method == http.MethodPost {
		return invalidBody()
	}
	q, _, e := timelineQuery(r, false)
	if e != nil {
		return e
	}
	result, e := s.timeline.Buckets(r.Context(), actor, q)
	if e != nil {
		return e
	}
	writeJSON(w, 200, result)
	return nil
}

// timelineBucket 将 actor/r 对应的原平行数组 JSON 原样作为对象写入 w，不转成 JSON 字符串。
func (s *Server) timelineBucket(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	if e := requiredQuery(r, inputRequirement{Name: "timeBucket", Type: "string"}); e != nil {
		return e
	}
	if actor.SharedLink != nil && r.Method == http.MethodPost {
		return invalidBody()
	}
	q, bucket, e := timelineQuery(r, true)
	if e != nil {
		return e
	}
	raw, e := s.timeline.Bucket(r.Context(), actor, q, bucket)
	if e != nil {
		return e
	}
	writeJSON(w, 200, json.RawMessage(raw))
	return nil
}
