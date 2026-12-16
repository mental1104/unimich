package httpapi

import (
	"encoding/json"
	"github.com/go-chi/chi/v5"
	"github.com/mental1104/immich/server/internal/domain"
	"math"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// personAnyUUID 沿用 userId/sharedById/sharedWithId 的任意版本 UUID 校验，含 nil/max 特殊值。
var personAnyUUID = regexp.MustCompile(`(?i)^([0-9a-f]{8}-[0-9a-f]{4}-[1-8][0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}|00000000-0000-0000-0000-000000000000|ffffffff-ffff-ffff-ffff-ffffffffffff)$`)

// peopleRoutes 注册原人物管理及两个合并入口；共享和面孔由各自用例注册。
func (s *Server) peopleRoutes(r chi.Router) {
	s.route(r, "GET", "/api/fork/people/graph", "person.read", false, s.peopleGraph)
	s.route(r, "POST", "/api/people/merge", "person.merge", false, s.peopleMerge)
	s.route(r, "POST", "/api/people/{id}/merge", "person.merge", false, s.peopleMerge)
	s.route(r, "GET", "/api/people", "person.read", false, s.peopleList)
	s.route(r, "POST", "/api/people", "person.create", false, s.personCreate)
	s.route(r, "PUT", "/api/people", "person.update", false, s.peopleUpdate)
	s.route(r, "DELETE", "/api/people", "person.delete", false, s.peopleDelete)
	s.route(r, "GET", "/api/people/{id}", "person.read", false, s.personGet)
	s.route(r, "PUT", "/api/people/{id}", "person.update", false, s.personUpdate)
	s.route(r, "PATCH", "/api/people/{id}", "person.update", false, s.personUpdate)
	s.route(r, "DELETE", "/api/people/{id}", "person.delete", false, s.peopleDelete)
	s.route(r, "GET", "/api/people/{id}/statistics", "person.statistics", false, s.personStatistics)
	s.route(r, "GET", "/api/people/{id}/thumbnail", "person.read", false, s.personThumbnail)
}

// peopleMerge 校验 actor/r 的有序 v4 IDs；旧路径把 path ID 放在最前，向 w 返回原 200 逐项结果。
func (s *Server) peopleMerge(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	var body struct {
		IDs *[]string `json:"ids" required:"true"`
	}
	if e := decode(r, &body); e != nil {
		return e
	}
	if body.IDs == nil {
		return invalidBody()
	}
	ids := *body.IDs
	for _, id := range ids {
		if !validID(id) {
			return invalidBody()
		}
	}
	if id := chi.URLParam(r, "id"); id != "" {
		if !validID(id) {
			return invalidBody()
		}
		ids = append([]string{id}, ids...)
	}
	results, e := s.people.Merge(r.Context(), actor, ids)
	if e != nil {
		return e
	}
	writeJSON(w, 200, results)
	return nil
}

// personUserDTO 用 userDTO 保留原头像颜色算法与 PG 嵌套时间格式，row 只含公开字段。
func personUserDTO(row domain.PersonSharedUser) map[string]any {
	user := userDTO(domain.User{ID: row.ID, Email: row.Email, Name: row.Name, ProfileImagePath: row.ProfileImagePath, AvatarColor: row.AvatarColor, ProfileChangedText: row.ProfileChangedAt})
	return map[string]any{"id": user.ID, "email": user.Email, "name": user.Name, "profileImagePath": user.ProfileImagePath, "avatarColor": user.AvatarColor, "profileChangedAt": user.ProfileChangedAt, "role": row.Role}
}

// personDTO 将 p 映射原公开人物结构，nil color 省略；不泄露 owner 或特征面孔内部字段。
func personDTO(p domain.Person) map[string]any {
	other := p.OtherPeople
	if other == nil {
		other = []domain.OtherPerson{}
	}
	by := make([]map[string]any, 0, len(p.SharedBy))
	for _, u := range p.SharedBy {
		by = append(by, personUserDTO(u))
	}
	with := make([]map[string]any, 0, len(p.SharedWith))
	for _, u := range p.SharedWith {
		with = append(with, personUserDTO(u))
	}
	result := map[string]any{"id": p.ID, "name": p.Name, "birthDate": p.BirthDate, "thumbnailPath": p.Thumbnail, "isHidden": p.Hidden, "isFavorite": p.Favorite, "updatedAt": dateTime(p.UpdatedAt), "otherPeople": other, "sharedBy": by, "sharedWith": with}
	if p.Color != nil {
		result["color"] = *p.Color
	}
	return result
}

// parsePersonPatch 校验 raw 的 create/update DTO；create 允许空对象；bulk 的 id 已满足原 refine，单项 update 必须显式包含业务字段。
func parsePersonPatch(raw map[string]json.RawMessage, create, bulk bool) (domain.PersonPatch, error) {
	p := domain.PersonPatch{}
	if raw == nil {
		return p, invalidBody()
	}
	for field, value := range raw {
		text := string(value)
		switch field {
		case "name":
			var name string
			if text == "null" || json.Unmarshal(value, &name) != nil {
				return p, invalidBody()
			}
			p.Name = &name
		case "birthDate":
			p.SetBirthDate = true
			if text == "null" {
				continue
			}
			var date string
			if json.Unmarshal(value, &date) != nil {
				return p, invalidBody()
			}
			if date != "" {
				// 源 Date refine 支持日期与 ISO 时间；数据库仍按原日期列规则解析原字符串。
				var parsed time.Time
				var e error
				for _, layout := range []string{time.RFC3339Nano, "2006-01-02", "2006-01", "2006", "01/02/2006", "January 2, 2006"} {
					parsed, e = time.Parse(layout, date)
					if e == nil {
						break
					}
				}
				if e != nil || parsed.After(time.Now()) {
					return p, invalidBody()
				}
			}
			p.BirthDate = &date
		case "isHidden", "isFavorite":
			var flag bool
			if text == "null" || json.Unmarshal(value, &flag) != nil {
				return p, invalidBody()
			}
			if field == "isHidden" {
				p.Hidden = &flag
			} else {
				p.Favorite = &flag
			}
		case "color":
			p.SetColor = true
			if text == "null" {
				continue
			}
			var color string
			if json.Unmarshal(value, &color) != nil || !tagColorPattern.MatchString(color) {
				return p, invalidBody()
			}
			if !strings.HasPrefix(color, "#") {
				color = "#" + color
			}
			p.Color = &color
		case "featureFaceAssetId", "userId":
			if create {
				continue
			}
			var id string
			if text == "null" || json.Unmarshal(value, &id) != nil {
				return p, invalidBody()
			}
			if field == "featureFaceAssetId" {
				if !validID(id) {
					return p, invalidBody()
				}
				p.FeatureAssetID = &id
			} else {
				if !personAnyUUID.MatchString(id) {
					return p, invalidBody()
				}
				p.OwnerID = &id
			}
		}
	}
	if !create && !bulk && p.Name == nil && !p.SetBirthDate && p.Hidden == nil && p.Favorite == nil && !p.SetColor && p.FeatureAssetID == nil {
		return p, hlsValidation([]domain.ValidationIssue{{Code: "custom", JSONPath: []any{}, Message: "At least one of the following fields is required: name, birthDate, isHidden, isFavorite, color, featureFaceAssetId"}})
	}
	return p, nil
}

// personCreate 校验 actor 的 r 创建请求，向 w 返回实际新增版本及原 201 状态。
func (s *Server) personCreate(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	var raw map[string]json.RawMessage
	if e := decode(r, &raw); e != nil {
		return e
	}
	patch, e := parsePersonPatch(raw, true, false)
	if e != nil {
		return e
	}
	p, e := s.people.Create(r.Context(), actor, patch)
	if e != nil {
		return e
	}
	writeJSON(w, 201, personDTO(p))
	return nil
}

// personGet 校验 r 的 UUID 并返回 actor 本人的人物版本，不允许管理员跨 owner 读取。
func (s *Server) personGet(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	id, e := tagID(r)
	if e != nil {
		return e
	}
	p, e := s.people.Get(r.Context(), actor, id)
	if e != nil {
		return e
	}
	writeJSON(w, 200, personDTO(p))
	return nil
}

// personUpdate 校验 r 的显式字段，向 w 返回 actor 已获授权修改后的真实记录。
func (s *Server) personUpdate(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	id, e := tagID(r)
	if e != nil {
		return e
	}
	var raw map[string]json.RawMessage
	if e = decode(r, &raw); e != nil {
		return e
	}
	patch, e := parsePersonPatch(raw, false, false)
	if e != nil {
		return e
	}
	p, e := s.people.Update(r.Context(), actor, id, patch)
	if e != nil {
		return e
	}
	writeJSON(w, 200, personDTO(p))
	return nil
}

// peopleUpdate 先验证 r 全部 DTO，再按原顺序逐项调用 actor 更新；业务失败返回 unknown，不回滚其他成功项。
func (s *Server) peopleUpdate(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	var body struct {
		People *[]map[string]json.RawMessage `json:"people" required:"true"`
	}
	if e := decode(r, &body); e != nil {
		return e
	}
	if body.People == nil {
		return invalidBody()
	}
	type item struct {
		id    string
		patch domain.PersonPatch
	}
	items := make([]item, 0, len(*body.People))
	for _, raw := range *body.People {
		var id string
		if raw == nil || json.Unmarshal(raw["id"], &id) != nil || !validID(id) {
			return invalidBody()
		}
		patch, e := parsePersonPatch(raw, false, true)
		if e != nil {
			return e
		}
		items = append(items, item{id, patch})
	}
	results := make([]map[string]any, 0, len(items))
	for _, item := range items {
		// 原 bulk service 忽略 color 字段；保留其单项校验后再忽略的兼容行为。
		item.patch.Color = nil
		item.patch.SetColor = false
		_, e := s.people.Update(r.Context(), actor, item.id, item.patch)
		row := map[string]any{"id": item.id, "success": e == nil}
		if e != nil {
			row["error"] = "unknown"
		}
		results = append(results, row)
	}
	writeJSON(w, 200, results)
	return nil
}

// peopleDelete 对 r 单项默认空 body 或批量 ids 先做完整验证，再执行 actor 的删除；返回原 204。
func (s *Server) peopleDelete(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	id := chi.URLParam(r, "id")
	raw := map[string]json.RawMessage{}
	if r.ContentLength != 0 {
		if e := decode(r, &raw); e != nil {
			return e
		}
	}
	if raw == nil {
		return invalidBody()
	}
	// 旧单项路径由URL提供ID，只有批量入口要求body.ids；不改变单项空body兼容。
	if id == "" {
		if e := requiredInput(raw, inputRequirement{Name: "ids", Type: "array"}); e != nil {
			return e
		}
	}
	var owner *string
	if v, ok := raw["userId"]; ok {
		var value string
		if string(v) == "null" || json.Unmarshal(v, &value) != nil {
			return invalidBody()
		}
		owner = &value
	}
	var ids []string
	if id != "" {
		if !validID(id) {
			return invalidBody()
		}
		ids = []string{id}
	} else {
		v, ok := raw["ids"]
		if !ok || string(v) == "null" || json.Unmarshal(v, &ids) != nil {
			return invalidBody()
		}
		for _, id := range ids {
			if !validID(id) {
				return invalidBody()
			}
		}
	}
	if e := s.people.Delete(r.Context(), actor, ids, owner); e != nil {
		return e
	}
	w.WriteHeader(204)
	return nil
}

// peopleList 校验 r 的原分页/筛选参数，向 w 输出 actor 的完整分页外壳。
func (s *Server) peopleList(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	q := domain.PeopleQuery{Page: 1, Size: 500}
	ratings, err := parseRatingsQuery(r)
	if err != nil || (actor.SharedLink != nil && len(ratings) > 0) {
		return invalidBody()
	}
	q.Ratings = ratings
	var e error
	q.Hidden, e = queryBool(r, "isHidden")
	if e != nil {
		return e
	}
	q.Favorite, e = queryBool(r, "isFavorite")
	if e != nil {
		return e
	}
	hidden, e := queryBool(r, "withHidden")
	if e != nil {
		return e
	}
	if hidden != nil {
		q.WithHidden = *hidden
	}
	for field, target := range map[string]**string{"name": &q.Name, "sharedById": &q.SharedByID, "sharedWithId": &q.SharedWithID, "closestPersonId": &q.ClosestPersonID, "closestAssetId": &q.ClosestFaceID} {
		values, ok := r.URL.Query()[field]
		if !ok {
			continue
		}
		if len(values) != 1 {
			return invalidBody()
		}
		value := values[0]
		if field != "name" {
			valid := personAnyUUID.MatchString(value)
			if strings.HasPrefix(field, "closest") {
				valid = validID(value)
			}
			if !valid {
				return invalidBody()
			}
		}
		*target = &value
	}
	for _, field := range []string{"page", "size"} {
		values, ok := r.URL.Query()[field]
		if !ok {
			continue
		}
		if len(values) != 1 {
			return invalidBody()
		}
		n, e := strconv.ParseFloat(strings.TrimSpace(values[0]), 64)
		if e != nil || math.IsNaN(n) || math.IsInf(n, 0) || math.Trunc(n) != n || n < 1 || n > 9007199254740991 || (field == "size" && n > 1000) {
			return invalidBody()
		}
		if field == "page" {
			q.Page = int64(n)
		} else {
			q.Size = int32(n)
		}
	}
	if actor.SharedLink == nil && q.ClosestPersonID == nil && q.ClosestFaceID == nil {
		switch r.Header.Get("X-Unimich-People-Order") {
		case "saved", "grouped":
			q.Grouped = r.Header.Get("X-Unimich-People-Order") == "grouped"
			q.WebOrder = true
		case "recent":
			q.Recent = true
		}
	}
	if mode := r.Header.Get("X-Unimich-People-Visibility"); actor.SharedLink == nil && (mode == "regular" || mode == "ignored") {
		ignored := mode == "ignored"
		q.Ignored = &ignored
	}
	page, e := s.people.List(r.Context(), actor, q)
	if e != nil {
		return e
	}
	people := make([]map[string]any, 0, len(page.People))
	for _, p := range page.People {
		people = append(people, personDTO(p))
	}
	writeJSON(w, 200, map[string]any{"total": page.Total, "hidden": page.Hidden, "people": people, "hasNextPage": page.HasNextPage})
	return nil
}

// personStatistics 校验 actor/r 的人物 ID，向 w 返回可见资产去重数。
func (s *Server) personStatistics(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	id, e := tagID(r)
	if e != nil {
		return e
	}
	count, e := s.people.Statistics(r.Context(), actor, id)
	if e != nil {
		return e
	}
	writeJSON(w, 200, map[string]int64{"assets": count})
	return nil
}

// personThumbnail 仅发送 actor/r 已授权打开的 JPEG，禁止公共缓存；打开流由本处理器关闭。
func (s *Server) personThumbnail(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	id, e := tagID(r)
	if e != nil {
		return e
	}
	file, e := s.people.Thumbnail(r.Context(), actor, id)
	if e != nil {
		// 原控制器经sendFile把回调内的访问/查找/打开错误统一转为404；scope和路径参数校验仍在外层保留。
		return &domain.Fault{Kind: domain.Missing, Message: "Not Found"}
	}
	defer file.Stream.Close()
	w.Header().Set("Content-Type", file.ContentType)
	w.Header().Set("Cache-Control", "private, no-cache, no-transform")
	http.ServeContent(w, r, "", file.Stat.ModifiedAt, file.Stream)
	return nil
}

func (s *Server) peopleGraph(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	w.Header().Set("Cache-Control", "private, no-store")
	for _, permission := range []string{"asset.read", "album.read"} {
		if err := s.identity.Authorize(actor, permission, false); err != nil {
			return err
		}
	}
	edges, err := s.people.Graph(r.Context(), actor)
	if err != nil {
		return err
	}
	if edges == nil {
		writeJSON(w, 202, []domain.PeopleEdge{})
		return nil
	}
	if r.URL.Query().Has("from") {
		return graphEvidence(w, r, edges)
	}
	writeJSON(w, 200, edges)
	return nil
}

// 仅对已经过当前账号绑定和权限检查的边分页，不能按任意资产 ID 查询。
func graphEvidence(w http.ResponseWriter, r *http.Request, edges []domain.PeopleEdge) error {
	q := r.URL.Query()
	from, to, kind := q.Get("from"), q.Get("to"), q.Get("kind")
	page, err := strconv.Atoi(q.Get("page"))
	if err != nil || page < 1 || page > 10000000 || !validID(from) || !validID(to) || from == to || (kind != "near" && kind != "time" && kind != "together") {
		return invalidBody()
	}
	const size = 24
	result := []domain.PeopleSample{}
	total := 0
	for _, e := range edges {
		if e.Kind != kind || e.From != from || e.To != to {
			continue
		}
		total = len(e.Samples)
		for i := total - 1 - (page-1)*size; i >= 0 && len(result) < size; i-- {
			result = append(result, e.Samples[i])
		}
		break
	}
	writeJSON(w, 200, map[string]any{"items": result, "total": total, "pages": (total + size - 1) / size})
	return nil
}
