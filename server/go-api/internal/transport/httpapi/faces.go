package httpapi

import (
	"encoding/json"
	"errors"
	"github.com/go-chi/chi/v5"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"math"
	"net/http"
)

// faceError 保留已声明的资源/校验错误；其余异常沿用源控制器的操作消息，禁止泄漏 SQL 或文件路径。
func faceError(err error, message string) error {
	var fault *domain.Fault
	if errors.As(err, &fault) {
		return err
	}
	return &domain.Fault{Kind: domain.Internal, Message: message}
}

// faceRoutes 注册四个原手工面孔入口；face.update 的路径 id 是目标人物组，正文 id 才是面孔。
func (s *Server) faceRoutes(r chi.Router) {
	s.route(r, "PUT", "/api/people/{id}/reassign", "person.reassign", false, s.faceBatchReassign)
	s.route(r, "POST", "/api/faces", "face.create", false, s.faceCreate)
	s.route(r, "GET", "/api/faces", "face.read", false, s.faceList)
	s.route(r, "PUT", "/api/faces/{id}", "face.update", false, s.faceReassign)
	s.route(r, "DELETE", "/api/faces/{id}", "face.delete", false, s.faceDelete)
}

// faceNumber 按原 JSON.stringify 规则编码 value；编辑投影中的 NaN/Infinity 变为 null 而非非法 JSON。
func faceNumber(value float64) any {
	if math.IsNaN(value) || math.IsInf(value, 0) {
		return nil
	}
	return value
}

// faceDTO 输出 face 的原框字段和查看者人物版本，未授权命名版本必须为 null。
func faceDTO(face domain.Face) map[string]any {
	var person any
	if face.Person != nil {
		person = personDTO(*face.Person)
	}
	b := face.Box
	return map[string]any{"id": face.ID, "imageWidth": faceNumber(b.ImageWidth), "imageHeight": faceNumber(b.ImageHeight), "boundingBoxX1": faceNumber(b.X1), "boundingBoxX2": faceNumber(b.X2), "boundingBoxY1": faceNumber(b.Y1), "boundingBoxY2": faceNumber(b.Y2), "sourceType": face.Source, "person": person}
}

// faceCreate 从 r 校验原 DTO 的必填整数，不新增非负/图片范围限制；actor 权限由用例验证，成功向 w 返回空 201。
func (s *Server) faceCreate(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	var raw map[string]json.RawMessage
	if e := decode(r, &raw); e != nil {
		return e
	}
	if e := requiredInput(raw, inputRequirement{Name: "personId", Type: "string"}, inputRequirement{Name: "assetId", Type: "string"}, inputRequirement{Name: "imageWidth", Type: "number"}, inputRequirement{Name: "imageHeight", Type: "number"}, inputRequirement{Name: "x", Type: "number"}, inputRequirement{Name: "y", Type: "number"}, inputRequirement{Name: "width", Type: "number"}, inputRequirement{Name: "height", Type: "number"}); e != nil {
		return e
	}
	if raw == nil {
		return invalidBody()
	}
	input := domain.FaceCreate{}
	for field, target := range map[string]*string{"assetId": &input.AssetID, "personId": &input.PersonID} {
		value, ok := raw[field]
		if !ok || json.Unmarshal(value, target) != nil || !validID(*target) {
			return invalidBody()
		}
	}
	if value, ok := raw["userId"]; ok {
		var id string
		if json.Unmarshal(value, &id) != nil || !validID(id) {
			return invalidBody()
		}
	}
	for field, target := range map[string]*int64{"imageWidth": &input.ImageWidth, "imageHeight": &input.ImageHeight, "x": &input.X, "y": &input.Y, "width": &input.Width, "height": &input.Height} {
		value, ok := raw[field]
		var number float64
		if !ok || string(value) == "null" || json.Unmarshal(value, &number) != nil || math.IsNaN(number) || math.IsInf(number, 0) || math.Trunc(number) != number || math.Abs(number) > 9007199254740991 {
			return invalidBody()
		}
		*target = int64(number)
	}
	if e := s.faces.Create(r.Context(), actor, input); e != nil {
		return faceError(e, "Failed to create face")
	}
	w.WriteHeader(201)
	return nil
}

// faceList 校验 r 的单一 asset id，向 w 返回 actor 可读资产的真实面孔列表；不支持匿名分享身份。
func (s *Server) faceList(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	if e := requiredQuery(r, inputRequirement{Name: "id", Type: "string"}); e != nil {
		return e
	}
	values := r.URL.Query()["id"]
	if len(values) != 1 || !validID(values[0]) {
		return invalidBody()
	}
	faces, e := s.faces.List(r.Context(), actor, values[0])
	if e != nil {
		return faceError(e, "Failed to get faces")
	}
	result := make([]map[string]any, 0, len(faces))
	for _, face := range faces {
		result = append(result, faceDTO(face))
	}
	writeJSON(w, 200, result)
	return nil
}

// faceReassign 校验 r 的目标组与面孔 UUID，向 w 返回 actor 在迁移后重读的目标人物版本。
func (s *Server) faceReassign(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	target, e := tagID(r)
	if e != nil {
		return e
	}
	var body struct {
		ID *string `json:"id" required:"true"`
	}
	if e = decode(r, &body); e != nil {
		return e
	}
	if body.ID == nil || !validID(*body.ID) {
		return invalidBody()
	}
	person, e := s.faces.Reassign(r.Context(), actor, target, *body.ID)
	if e != nil {
		return faceError(e, "Failed to reassign faces by id")
	}
	writeJSON(w, 200, personDTO(person))
	return nil
}

// faceDelete 要求 r 的 force 显式为布尔值，依 actor 所有权删除单张面孔，向 w 返回空 204。
func (s *Server) faceDelete(w http.ResponseWriter, r *http.Request, actor domain.Actor) error {
	id, e := tagID(r)
	if e != nil {
		return e
	}
	var body struct {
		Force *bool `json:"force" required:"true"`
	}
	if e = decode(r, &body); e != nil {
		return e
	}
	if body.Force == nil {
		return invalidBody()
	}
	if e = s.faces.Delete(r.Context(), actor, id, *body.Force); e != nil {
		return faceError(e, "Failed to delete face")
	}
	w.WriteHeader(204)
	return nil
}
