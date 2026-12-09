package application

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"strings"
	"time"

	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
)

// WorkerMetadataNotifications 实现原NotificationService元数据监听者，只读实际关系并发布公开资产更新。
// 不把API详情的owner/stack/taskStatuses附加到原查询未加载的通知中。
type WorkerMetadataNotifications struct {
	store  ports.WorkerMetadataNotificationStore
	sender ports.WorkerMetadataNotificationSender
}

// NewWorkerMetadataNotifications 借用store/sender，不启动订阅或查询；资源归装配方所有。
func NewWorkerMetadataNotifications(store ports.WorkerMetadataNotificationStore, sender ports.WorkerMetadataNotificationSender) *WorkerMetadataNotifications {
	return &WorkerMetadataNotifications{store, sender}
}

// WorkerMetadataAssetUpdated 在ctx下读取id的原通知快照，owner决定人物版本和接收房间；缺失资产不发送，查询/映射错误传播。
func (s *WorkerMetadataNotifications) WorkerMetadataAssetUpdated(ctx context.Context, id, owner string) error {
	row, err := s.store.WorkerMetadataNotificationAsset(ctx, id, owner)
	if err != nil || row == nil {
		return err
	}
	data, err := workerMetadataPublicAsset(*row, owner)
	if err != nil {
		return err
	}
	return s.sender.SendWorkerMetadataAssetUpdate(ctx, owner, data)
}

// workerMetadataEventDate 把原顶层Date字段转换为毫秒UTC字符串，嵌套JSON日期不经过这个转换。
func workerMetadataEventDate(value time.Time) string {
	return value.UTC().Format("2006-01-02T15:04:05.000Z")
}

// workerMetadataPublicAsset 映射原mapAsset/getByIdsWithAllRelationsButStacks组合；viewer只控制收藏和已查得的人物版本。
// 嵌套日期沿PG JSON文本保留；未知EXIF字段不外泄，重复人物按首张可见脸去重，NULL关系按原省略或空数组处理。
func workerMetadataPublicAsset(view ports.WorkerMetadataNotificationAsset, viewer string) (json.RawMessage, error) {
	a := view.Asset
	var thumbhash any
	if a.Thumbhash != nil {
		thumbhash = base64.StdEncoding.EncodeToString(a.Thumbhash)
	}
	data := map[string]any{"id": a.ID, "createdAt": workerMetadataEventDate(a.CreatedAt), "ownerId": a.OwnerID, "libraryId": a.LibraryID, "type": a.Type, "originalPath": a.OriginalPath, "originalFileName": a.OriginalName, "originalMimeType": domain.MediaMIME(a.OriginalName), "thumbhash": thumbhash, "fileCreatedAt": workerMetadataEventDate(a.FileCreatedAt), "fileModifiedAt": workerMetadataEventDate(a.FileModifiedAt), "localDateTime": workerMetadataEventDate(a.LocalDateTime), "updatedAt": workerMetadataEventDate(a.UpdatedAt), "isFavorite": viewer == a.OwnerID && a.Favorite, "isArchived": a.Visibility == "archive", "isTrashed": a.DeletedAt != nil, "visibility": a.Visibility, "duration": a.Duration, "livePhotoVideoId": a.LivePhotoVideoID, "checksum": base64.StdEncoding.EncodeToString(a.Hash), "isOffline": a.Offline, "hasMetadata": true, "duplicateId": a.DuplicateID, "resized": true, "width": a.Width, "height": a.Height, "isEdited": a.Edited}
	var exif map[string]any
	if err := json.Unmarshal(view.EXIF, &exif); err != nil {
		return nil, err
	}
	if exif != nil {
		public := map[string]any{}
		for _, key := range []string{"make", "model", "exifImageWidth", "exifImageHeight", "fileSizeInByte", "orientation", "dateTimeOriginal", "modifyDate", "timeZone", "lensModel", "fNumber", "focalLength", "iso", "exposureTime", "latitude", "longitude", "city", "state", "country", "description", "projectionType", "rating"} {
			public[key] = exif[key]
		}
		// 原mapExif对JSON number的0使用truthy判断，不能把0误发为已知文件大小。
		if size, ok := public["fileSizeInByte"].(float64); ok && size == 0 {
			public["fileSizeInByte"] = nil
		}
		data["exifInfo"] = public
	}
	var tags []map[string]any
	if err := json.Unmarshal(view.Tags, &tags); err != nil {
		return nil, err
	}
	publicTags := make([]any, 0, len(tags))
	for _, tag := range tags {
		value, _ := tag["value"].(string)
		parts := strings.Split(value, "/")
		public := map[string]any{"id": tag["id"], "name": parts[len(parts)-1], "value": value, "createdAt": tag["createdAt"], "updatedAt": tag["updatedAt"]}
		for _, key := range []string{"parentId", "color"} {
			if tag[key] != nil {
				public[key] = tag[key]
			}
		}
		publicTags = append(publicTags, public)
	}
	data["tags"] = publicTags
	var people []map[string]any
	if err := json.Unmarshal(view.People, &people); err != nil {
		return nil, err
	}
	publicPeople := make([]any, 0, len(people))
	seen := map[string]bool{}
	for _, person := range people {
		if person == nil {
			continue
		}
		group, _ := person["personGroupId"].(string)
		if seen[group] {
			continue
		}
		seen[group] = true
		public := map[string]any{"id": group, "name": person["name"], "birthDate": person["birthDate"], "thumbnailPath": person["thumbnailPath"], "isHidden": person["isHidden"], "isFavorite": person["isFavorite"], "updatedAt": person["updatedAt"], "otherPeople": []any{}, "sharedBy": []any{}, "sharedWith": []any{}}
		if person["color"] != nil {
			public["color"] = person["color"]
		}
		publicPeople = append(publicPeople, public)
	}
	data["people"] = publicPeople
	return json.Marshal(data)
}

var _ ports.WorkerMetadataAssetNotifier = (*WorkerMetadataNotifications)(nil)
