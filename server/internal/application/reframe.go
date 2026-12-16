package application

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"github.com/mental1104/immich/server/internal/domain"
	"io"
	"strconv"
	"time"
)

var cropSlot = make(chan struct{}, 1)

func cropArgs(edits []domain.AssetEdit) ([]string, error) {
	if len(edits) == 0 || edits[0].Action != "crop" || len(edits) > 4 {
		return nil, fault(domain.Invalid, "A crop is required")
	}
	var args []string
	for i, edit := range edits {
		var p domain.FaceEditParameters
		if json.Unmarshal(edit.Parameters, &p) != nil {
			return nil, fault(domain.Invalid, "Invalid edit")
		}
		switch edit.Action {
		case "crop":
			if i != 0 || p.Width < 1 || p.Height < 1 {
				return nil, fault(domain.Invalid, "Invalid crop")
			}
			for _, v := range []float64{p.X, p.Y, p.Width, p.Height} {
				if v < 0 || v > 200000 || v != float64(int(v)) {
					return nil, fault(domain.Invalid, "Invalid crop")
				}
				args = append(args, strconv.Itoa(int(v)))
			}
		case "rotate":
			if p.Angle != 0 && p.Angle != 90 && p.Angle != 180 && p.Angle != 270 {
				return nil, fault(domain.Invalid, "Invalid rotation")
			}
			args = append(args, strconv.Itoa(int(p.Angle)))
		case "mirror":
			if p.Axis != "vertical" && p.Axis != "horizontal" {
				return nil, fault(domain.Invalid, "Invalid mirror")
			}
			args = append(args, p.Axis)
		default:
			return nil, fault(domain.Invalid, "Unknown edit")
		}
	}
	return args, nil
}

// Crop 导出前后重新核对源文件身份。固定的源和参数只对应一个版本，响应丢失后允许重试。
func (c *PhotoEditCommitter) Crop(ctx context.Context, actor domain.Actor, w *PhotoEditWriter, id, checksum string, edits []domain.AssetEdit) (domain.PhotoEditVersion, error) {
	var row domain.PhotoEditVersion
	args, e := cropArgs(edits)
	if e != nil {
		return row, e
	}
	if e = c.update.requireMutable(ctx, actor, []string{id}); e != nil {
		return row, e
	}
	src, e := c.service.source(ctx, actor, id)
	if e != nil {
		return row, e
	}
	if src.Offline || src.LivePhotoVideoID != nil || checksum == "" || base64.StdEncoding.EncodeToString(src.Hash) != checksum {
		return row, fault(domain.Conflict, "Current still photo required")
	}
	if e = w.validateRoot(ctx); e != nil {
		return row, e
	}
	select {
	case cropSlot <- struct{}{}:
		defer func() { <-cropSlot }()
	default:
		return row, fault(domain.Unavailable, "Crop renderer busy")
	}
	recipe, _ := json.Marshal(edits)
	version := photoOriginalOperationID(id, checksum, string(recipe))
	rows, e := c.service.versions.PhotoEditVersions(ctx, actor.User.ID, id)
	if e != nil {
		return row, e
	}
	for _, existing := range rows {
		if existing.ID == version {
			return c.Commit(ctx, actor, id, version)
		}
	}
	renderer, ok := w.workspace.(interface {
		RenderCrop(context.Context, io.ReadSeekCloser, []string) ([]byte, error)
	})
	if !ok {
		return row, fault(domain.Unavailable, "Crop renderer unavailable")
	}
	stream, _, e := c.reader.OpenMedia(ctx, src.OriginalPath)
	if e != nil {
		return row, e
	}
	defer stream.Close()
	bounded, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	data, e := renderer.RenderCrop(bounded, stream, args)
	if e != nil {
		return row, fault(domain.Invalid, "Unable to render crop from original")
	}
	fresh, e := c.service.source(ctx, actor, id)
	if e != nil {
		return row, e
	}
	if base64.StdEncoding.EncodeToString(fresh.Hash) != checksum || !fresh.UpdatedAt.Equal(src.UpdatedAt) {
		return row, fault(domain.Conflict, "Source changed during crop")
	}
	if e = w.workspace.SaveUpload(ctx, actor.User.ID, version, "jpg", data); e != nil {
		return row, e
	}
	editor := "other"
	row, e = c.service.versions.CreatePhotoEditVersion(ctx, domain.PhotoEditVersion{ID: version, OwnerID: actor.User.ID, AssetID: id, AssetName: src.OriginalName, Kind: "upload", Editor: &editor, Filename: "crop-" + version + ".jpg", Extension: "jpg", Note: "Unimich crop " + string(recipe)})
	if e != nil {
		return row, e
	}
	return c.Commit(ctx, actor, id, row.ID)
}
