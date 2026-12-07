package application

import (
	"context"
	"encoding/base64"
	"encoding/hex"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"github.com/mental1104/immich/server/go-api/internal/ports"
	"strings"
	"time"
)

// bulkChecksum 保留 Node Buffer.from 的宽松 base64/hex 行为；source 以 UTF16 字符数 28 选择 base64，非法 hex 后缀截断。
func bulkChecksum(value string) []byte {
	length := 0
	for _, r := range value {
		length++
		if r > 0xffff {
			length++
		}
	}
	if length == 28 {
		var clean strings.Builder
		for _, r := range value {
			if r == '=' {
				break
			}
			if r == '-' {
				r = '+'
			}
			if r == '_' {
				r = '/'
			}
			if r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '+' || r == '/' {
				clean.WriteRune(r)
			}
		}
		result, _ := base64.RawStdEncoding.DecodeString(clean.String())
		if result == nil {
			return []byte{}
		}
		return result
	}
	out := make([]byte, 0, len(value)/2)
	for i := 0; i+1 < len(value); i += 2 {
		var one [1]byte
		if _, e := hex.Decode(one[:], []byte(value[i:i+2])); e != nil {
			break
		}
		out = append(out, one[0])
	}
	return out
}

// BulkCheck 在 ctx 下为 actor 查询 items；保留客户端 ID/输入顺序/重复项，不把预检当上传成功或写入资产。
func (s *Media) BulkCheck(ctx context.Context, actor domain.Actor, items []domain.UploadCheckItem) ([]domain.UploadCheckResult, error) {
	// 原查询对空 IN () 返回 SQL 错误，经错误拦截器成为稳定 500；兼容迁移不单独修复该行为。
	if len(items) == 0 {
		return nil, fault(domain.Internal, "Failed to check bulk upload")
	}
	checksums := make([][]byte, 0, len(items))
	for _, item := range items {
		checksums = append(checksums, bulkChecksum(item.Checksum))
	}
	matches, e := s.store.BulkUploadChecks(ctx, actor.User.ID, checksums)
	if e != nil {
		return nil, fault(domain.Internal, "Failed to check bulk upload")
	}
	lookup := make(map[string]domain.UploadMatch, len(matches))
	for _, match := range matches {
		lookup[string(match.Checksum)] = match
	}
	out := make([]domain.UploadCheckResult, 0, len(items))
	for i, item := range items {
		row := domain.UploadCheckResult{ID: item.ID, Action: "accept"}
		if duplicate, found := lookup[string(checksums[i])]; found {
			trashed := duplicate.Trashed
			row.Action = "reject"
			row.Reason = "duplicate"
			row.AssetID = duplicate.ID
			row.IsTrashed = &trashed
		}
		out = append(out, row)
	}
	return out, nil
}

// OwnAssetStatistics 在 ctx 下读取 actor 本人资源；locked 筛选必须有有效提升会话，管理员和 Key 不自动提升。
func (s *Identity) OwnAssetStatistics(ctx context.Context, actor domain.Actor, query domain.AssetStatisticsQuery) (domain.AssetStatistics, error) {
	if e := s.Authorize(actor, "asset.statistics", false); e != nil {
		return domain.AssetStatistics{}, e
	}
	if query.Visibility != nil && *query.Visibility == "locked" && (actor.Session == nil || actor.Session.PINExpiresAt == nil || !actor.Session.PINExpiresAt.After(time.Now())) {
		return domain.AssetStatistics{}, fault(domain.Unauthenticated, "Elevated permission is required")
	}
	return s.store.UserStatistics(ctx, actor.User.ID, query)
}

// AssetOperations 组合资产可写范围、原任务账本和固定队列；不将任务受理当作处理完成。
type AssetOperations struct {
	store  ports.AssetTaskStore
	update *AssetUpdate
	jobs   ports.AssetTaskProducer
}

// NewAssetOperations 借用 store/update/jobs，连接生命周期仍由装配层负责。
func NewAssetOperations(store ports.AssetTaskStore, update *AssetUpdate, jobs ports.AssetTaskProducer) *AssetOperations {
	return &AssetOperations{store: store, update: update, jobs: jobs}
}

// Run 在 ctx 下为 actor 的 request 检查整个批次后记账并入队；原禁用视频队列保留成功无操作语义。
func (s *AssetOperations) Run(ctx context.Context, actor domain.Actor, request domain.AssetTaskRequest) error {
	if e := s.update.requireMutable(ctx, actor, request.AssetIDs); e != nil {
		return e
	}
	// 原 metadata 类型查询对空 IN () 返回稳定 500；其他空任务列表仍为合法无操作。
	if len(request.AssetIDs) == 0 && request.Name == "refresh-metadata" {
		return fault(domain.Internal, "Failed to run asset jobs")
	}
	if len(request.AssetIDs) == 0 || request.Name == "transcode-video" {
		return nil
	}
	task := "thumbnail-generation"
	switch request.Name {
	case "refresh-faces":
		task = "face-detection"
	case "refresh-metadata":
		task = "metadata-extraction"
	}
	types := map[string]string{}
	var e error
	if request.Name == "refresh-metadata" {
		types, e = s.store.AssetTaskTypes(ctx, request.AssetIDs)
		if e != nil {
			return e
		}
	}
	if e = s.store.QueueAssetTasks(ctx, request.AssetIDs, task, request.Name == "refresh-metadata"); e != nil {
		return e
	}
	payloads := make([]domain.AssetTaskPayload, 0, len(request.AssetIDs))
	for _, id := range request.AssetIDs {
		payload := domain.AssetTaskPayload{ID: id}
		if request.Name == "refresh-metadata" {
			force := true
			payload.Force = &force
			payload.AssetType = types[id]
		}
		payloads = append(payloads, payload)
	}
	if e = s.jobs.EnqueueAssetTasks(ctx, request.Name, payloads); e != nil {
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		_ = s.store.FailAssetTasks(cleanup, request.AssetIDs, task, e.Error())
		return e
	}
	return nil
}

// RefreshCopiedMetadata 在 ctx 下为已完成复制的 id 按预先读取的 assetType 记账并投递原 force 作业。
// 不重做另一种资源权限检查；队列失败保留已经复制的文件/关系，并尽力标记原任务派发失败。
func (s *AssetOperations) RefreshCopiedMetadata(ctx context.Context, id, assetType string) error {
	ids := []string{id}
	if e := s.store.QueueAssetTasks(ctx, ids, "metadata-extraction", true); e != nil {
		return e
	}
	force := true
	if e := s.jobs.EnqueueAssetTasks(ctx, "refresh-metadata", []domain.AssetTaskPayload{{ID: id, Force: &force, AssetType: assetType}}); e != nil {
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		_ = s.store.FailAssetTasks(cleanup, ids, "metadata-extraction", e.Error())
		return e
	}
	return nil
}
