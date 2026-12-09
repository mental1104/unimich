package application

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
	"golang.org/x/text/cases"
	"golang.org/x/text/language"
	"math"
	"math/big"
	"regexp"
	"strconv"
	"strings"
)

// WorkerMetadataFaces 迁移原applyTaggedFaces私有分支，不拥有数据库、队列或随机源，不读取/修改媒体文件。
type WorkerMetadataFaces struct {
	store ports.WorkerMetadataFaceStore
	jobs  ports.WorkerThumbnailsJobs
	uuid  func() (string, error)
}

// NewWorkerMetadataFaces 借用store/jobs/uuid；只有确实创建新组/脸时调用uuid，调用者负责共享资源生命周期。
func NewWorkerMetadataFaces(store ports.WorkerMetadataFaceStore, jobs ports.WorkerThumbnailsJobs, uuid func() (string, error)) *WorkerMetadataFaces {
	return &WorkerMetadataFaces{store, jobs, uuid}
}

var metadataFaceDecimal = regexp.MustCompile(`^[+-]?(?:Infinity|(?:(?:[0-9]+(?:\.[0-9]*)?|\.[0-9]+)(?:[eE][+-]?[0-9]+)?))$`)

// metadataFaceNumberText 保留JS Number的精确空白/Infinity/十六进制边界，不把Go额外接受的Inf或hex-float当数字。
func metadataFaceNumberText(value string) float64 {
	value = strings.Trim(value, " \t\n\v\f\r\u00a0\ufeff\u1680\u2000\u2001\u2002\u2003\u2004\u2005\u2006\u2007\u2008\u2009\u200a\u2028\u2029\u202f\u205f\u3000")
	if value == "" {
		return 0
	}
	if len(value) > 2 && value[0] == '0' {
		base := 0
		switch value[1] {
		case 'x', 'X':
			base = 16
		case 'o', 'O':
			base = 8
		case 'b', 'B':
			base = 2
		}
		if base != 0 {
			integer, ok := new(big.Int).SetString(value[2:], base)
			if !ok || strings.HasPrefix(value[2:], "+") || strings.HasPrefix(value[2:], "-") {
				return math.NaN()
			}
			n, _ := new(big.Float).SetInt(integer).Float64()
			return n
		}
	}
	if !metadataFaceDecimal.MatchString(value) {
		return math.NaN()
	}
	n, err := strconv.ParseFloat(value, 64)
	if err != nil && !math.IsInf(n, 0) {
		return math.NaN()
	}
	return n
}

// metadataFaceArrayText 沿JS Array.toString递归连接，不把[true]误当数字1；只用于JSON坐标边界。
func metadataFaceArrayText(value any) string {
	switch v := value.(type) {
	case nil:
		return ""
	case string:
		return v
	case bool:
		return strconv.FormatBool(v)
	case float64:
		raw, _ := json.Marshal(v)
		return string(raw)
	case []any:
		items := make([]string, len(v))
		for i, item := range v {
			items[i] = metadataFaceArrayText(item)
		}
		return strings.Join(items, ",")
	default:
		return "[object Object]"
	}
}

// metadataFaceNumber 在原Number调用位置转换raw，缺失undefined为NaN，null为0，不提前校验或截断边框。
func metadataFaceNumber(raw json.RawMessage) float64 {
	if len(raw) == 0 {
		return math.NaN()
	}
	var value any
	if json.Unmarshal(raw, &value) != nil {
		return math.NaN()
	}
	switch v := value.(type) {
	case nil:
		return 0
	case float64:
		return v
	case bool:
		if v {
			return 1
		}
		return 0
	case string:
		return metadataFaceNumberText(v)
	case []any:
		return metadataFaceNumberText(metadataFaceArrayText(v))
	default:
		return math.NaN()
	}
}

// metadataFaceSQLNumber 投影Node pg对Number的文本绑定；非有限数不能在Go编码器处提前失败或静默改为NULL。
func metadataFaceSQLNumber(value float64) json.RawMessage {
	text := ""
	switch {
	case math.IsNaN(value):
		text = "NaN"
	case math.IsInf(value, 1):
		text = "Infinity"
	case math.IsInf(value, -1):
		text = "-Infinity"
	default:
		raw, _ := json.Marshal(value)
		text = string(raw)
	}
	raw, _ := json.Marshal(text)
	return raw
}

// metadataFaceSQLDimension 保留原原始维度的驱动绑定；原null/undefined进入数据库仍为NULL，字符串不先数值化。
func metadataFaceSQLDimension(raw json.RawMessage) json.RawMessage {
	if len(raw) == 0 || string(raw) == "null" {
		return json.RawMessage("null")
	}
	var value any
	if json.Unmarshal(raw, &value) != nil {
		return json.RawMessage("null")
	}
	switch v := value.(type) {
	case float64:
		return metadataFaceSQLNumber(v)
	case string:
		out, _ := json.Marshal(v)
		return out
	case bool:
		out, _ := json.Marshal(strconv.FormatBool(v))
		return out
	default:
		out, _ := json.Marshal(string(raw))
		return out
	}
}

// Apply 在ctx下导入asset的RegionInfo/Orientation；rawTags可只包含这两项投影，不需要序列化日期对象。
// 原组/人物/缩略图入队先于原子脸刷新，最后才补faceAssetId；失败不能回滚前序已提交结果。
func (s *WorkerMetadataFaces) Apply(ctx context.Context, asset ports.WorkerMetadataFaceAsset, rawTags json.RawMessage) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	var tags map[string]json.RawMessage
	if err := json.Unmarshal(rawTags, &tags); err != nil {
		return err
	}
	var info map[string]json.RawMessage
	if json.Unmarshal(tags["RegionInfo"], &info) != nil || !domain.JSONTruthy(info["AppliedToDimensions"]) {
		return nil
	}
	var regions []json.RawMessage
	if err := json.Unmarshal(info["RegionList"], &regions); err != nil {
		return err
	}
	if len(regions) == 0 {
		return nil
	}
	names, err := s.store.WorkerMetadataPersonNames(ctx, asset.OwnerID)
	if err != nil {
		return err
	}
	lower := cases.Lower(language.Und)
	existing := map[string]string{}
	for _, name := range names {
		existing[lower.String(name.Name)] = name.PersonGroupID
	}
	var dimensions map[string]json.RawMessage
	_ = json.Unmarshal(info["AppliedToDimensions"], &dimensions)
	width, height := dimensions["W"], dimensions["H"]
	orientation := 0.0
	var orientationValue any
	orientationRaw, present := tags["Orientation"]
	_ = json.Unmarshal(orientationRaw, &orientationValue)
	if v, ok := orientationValue.(float64); ok {
		orientation = v
	}
	sideways := orientation >= 5 && orientation <= 8 && orientation == math.Trunc(orientation)
	if sideways {
		width, height = height, width
	}
	type regionValue struct {
		name json.RawMessage
		area map[string]json.RawMessage
	}
	values := make([]regionValue, len(regions))
	transform := present && orientationValue != float64(1)
	// 原orientRegionInfo先遍历整个列表；非默认方向下缺Area必须在生成任何UUID/人物之前失败。
	for i, raw := range regions {
		var region map[string]json.RawMessage
		if err := json.Unmarshal(raw, &region); err != nil {
			return err
		}
		if region == nil {
			return errors.New("invalid metadata face region")
		}
		values[i].name = region["Name"]
		if transform && (len(region["Area"]) == 0 || string(region["Area"]) == "null") {
			return errors.New("invalid metadata face region area")
		}
		_ = json.Unmarshal(region["Area"], &values[i].area)
		if values[i].area == nil && len(region["Area"]) > 0 && string(region["Area"]) != "null" {
			values[i].area = map[string]json.RawMessage{}
		}
	}
	missing := []ports.WorkerMetadataMissingPerson{}
	faces := []ports.WorkerMetadataImportedFace{}
	updates := []ports.WorkerMetadataPersonFace{}
	for _, region := range values {
		if !domain.JSONTruthy(region.name) {
			continue
		}
		var name string
		if err := json.Unmarshal(region.name, &name); err != nil {
			return errors.New("region.Name.toLowerCase is not a function")
		}
		key := lower.String(name)
		group := existing[key]
		if group == "" {
			group, err = s.uuid()
			if err != nil {
				return err
			}
		}
		if region.area == nil {
			return errors.New("invalid metadata face region area")
		}
		x, y, w, h := metadataFaceNumber(region.area["X"]), metadataFaceNumber(region.area["Y"]), metadataFaceNumber(region.area["W"]), metadataFaceNumber(region.area["H"])
		switch orientation {
		case 2:
			x = 1 - x
		case 3:
			x, y = 1-x, 1-y
		case 4:
			y = 1 - y
		case 5:
			x, y = y, x
		case 6:
			x, y = 1-y, x
		case 7:
			x, y = 1-y, 1-x
		case 8:
			x, y = y, 1-x
		}
		if sideways {
			w, h = h, w
		}
		id, err := s.uuid()
		if err != nil {
			return err
		}
		iw, ih := metadataFaceNumber(width), metadataFaceNumber(height)
		halfW, halfH := float64(w/2), float64(h/2)
		faces = append(faces, ports.WorkerMetadataImportedFace{ID: id, AssetID: asset.ID, PersonGroupID: group, ImageWidth: metadataFaceSQLDimension(width), ImageHeight: metadataFaceSQLDimension(height), BoundingBoxX1: metadataFaceSQLNumber(math.Floor(float64(x-halfW) * iw)), BoundingBoxY1: metadataFaceSQLNumber(math.Floor(float64(y-halfH) * ih)), BoundingBoxX2: metadataFaceSQLNumber(math.Floor(float64(x+halfW) * iw)), BoundingBoxY2: metadataFaceSQLNumber(math.Floor(float64(y+halfH) * ih))})
		if _, ok := existing[key]; ok {
			continue
		}
		// 不把刚创建的名字补进existing；原重复未知名字会创建独立组，不能在迁移时擅自合并身份。
		missing = append(missing, ports.WorkerMetadataMissingPerson{PersonGroupID: group, OwnerID: asset.OwnerID, ClusterGroupID: asset.ClusterGroupID, Name: name})
		updates = append(updates, ports.WorkerMetadataPersonFace{OwnerID: asset.OwnerID, PersonGroupID: group, FaceAssetID: id})
	}
	if len(missing) > 0 {
		if err = s.store.CreateWorkerMetadataGroups(ctx, missing); err != nil {
			return err
		}
		if err = s.store.CreateWorkerMetadataPeople(ctx, missing); err != nil {
			return err
		}
		jobs := make([]ports.WorkerThumbnailDispatch, len(missing))
		for i, person := range missing {
			jobs[i] = ports.WorkerThumbnailDispatch{Name: ports.WorkerThumbnailPersonJob, OwnerID: person.OwnerID, PersonGroupID: person.PersonGroupID}
		}
		if err = s.jobs.QueueWorkerThumbnails(ctx, jobs); err != nil {
			return err
		}
	}
	remove := []string{}
	for _, face := range asset.Faces {
		if face.SourceType == "exif" {
			remove = append(remove, face.ID)
		}
	}
	if len(faces) > 0 || len(remove) > 0 {
		if err = s.store.RefreshWorkerMetadataFaces(ctx, faces, remove); err != nil {
			return err
		}
	}
	if len(updates) > 0 {
		return s.store.UpdateWorkerMetadataPersonFaces(ctx, updates)
	}
	return ctx.Err()
}
