package socketio

import (
	"encoding/base64"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"time"
)

// assetUpdateDTO 仅映射原 update returning 裸资产字段，明确省略详情才有的 owner/tags/stack/tasks；EXIF 仅单项更新加载。
// row 已在应用层通过写权限，actor 只决定本人收藏标志；日期保持源毫秒 UTC，指纹已由存储选择客户端/原指纹。
func assetUpdateDTO(row domain.AssetDetail, actor domain.Actor) map[string]any {
	var thumbhash any
	if len(row.Thumbhash) > 0 {
		thumbhash = base64.StdEncoding.EncodeToString(row.Thumbhash)
	}
	result := map[string]any{"id": row.ID, "createdAt": assetEventDate(row.CreatedAt.UTC()), "ownerId": row.OwnerID, "libraryId": row.LibraryID, "type": row.Type, "originalPath": row.OriginalPath, "originalFileName": row.OriginalName, "originalMimeType": domain.MediaMIME(row.OriginalName), "thumbhash": thumbhash, "fileCreatedAt": assetEventDate(row.FileCreatedAt.UTC()), "fileModifiedAt": assetEventDate(row.FileModifiedAt.UTC()), "localDateTime": assetEventDate(row.LocalDateTime.UTC()), "updatedAt": assetEventDate(row.UpdatedAt.UTC()), "isFavorite": row.Favorite && actor.User.ID == row.OwnerID, "isArchived": row.Visibility == "archive", "isTrashed": row.DeletedAt != nil, "visibility": row.Visibility, "duration": row.Duration, "livePhotoVideoId": row.LivePhotoVideoID, "people": []string{}, "checksum": base64.StdEncoding.EncodeToString(row.Hash), "isOffline": row.Offline, "hasMetadata": true, "duplicateId": row.DuplicateID, "resized": true, "width": row.Width, "height": row.Height, "isEdited": row.Edited}
	if e := row.EXIF; e != nil {
		result["exifInfo"] = map[string]any{"make": e.Make, "model": e.Model, "exifImageWidth": e.Width, "exifImageHeight": e.Height, "fileSizeInByte": e.Size, "orientation": e.Orientation, "dateTimeOriginal": e.OriginalAt, "modifyDate": e.ModifiedAt, "timeZone": e.TimeZone, "lensModel": e.LensModel, "fNumber": e.FNumber, "focalLength": e.FocalLength, "iso": e.ISO, "exposureTime": e.ExposureTime, "latitude": e.Latitude, "longitude": e.Longitude, "city": e.City, "state": e.State, "country": e.Country, "description": e.Description, "projectionType": e.ProjectionType, "rating": e.Rating}
	}
	return result
}

// assetEventDate 将 value 的真实时间转换为源毫秒 UTC 字符串，不保留数据库内部偏移格式。
func assetEventDate(value time.Time) string { return value.UTC().Format("2006-01-02T15:04:05.000Z") }
