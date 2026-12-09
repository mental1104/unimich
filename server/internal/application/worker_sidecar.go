package application

import (
	"context"
	"encoding/json"
	"errors"
	"path"
	"strings"

	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
)

// WorkerSidecar 负责候选生成与侧车引用检查；写入元数据和解除编辑锁另由 SidecarWrite 实现。
type WorkerSidecar struct {
	store ports.WorkerSidecarStore
	files ports.WorkerSidecarReadability
	jobs  ports.WorkerSidecarCheckJobs
}

// NewWorkerSidecar 借用 store/files/jobs，不启动任务、读文件或连接 Redis；资源仍由角色关闭。
func NewWorkerSidecar(store ports.WorkerSidecarStore, files ports.WorkerSidecarReadability, jobs ports.WorkerSidecarCheckJobs) *WorkerSidecar {
	return &WorkerSidecar{store, files, jobs}
}

// workerSidecarCandidates 按原 path.parse/join 生成候选；保留重复路径、POSIX 反斜杠及隐藏文件名语义。
func workerSidecarCandidates(asset ports.WorkerSidecarAsset) ([]string, *string) {
	var previous *string
	for _, file := range asset.Files {
		if !file.IsEdited {
			value := file.Path
			previous = &value
			break
		}
	}
	result := []string{}
	if previous != nil && *previous != "" {
		result = append(result, *previous)
	}
	parsed := strings.TrimRight(asset.OriginalPath, "/")
	if parsed == "" && strings.HasPrefix(asset.OriginalPath, "/") {
		parsed = "/"
	}
	base := path.Base(parsed)
	ext := path.Ext(base)
	// Node 的 .profile 无扩展名；Go path.Ext 会返回整个文件名，不能直接 TrimSuffix。
	if ext == base || base == ".." {
		ext = ""
	}
	name := strings.TrimSuffix(base, ext)
	result = append(result, asset.OriginalPath+".xmp", path.Join(path.Dir(parsed), name)+".xmp")
	return result, previous
}

// HandleWorkerJob 在 ctx 下执行 sidecar 的 QueueAll/Check；普通 I/O/SQL/入队错误传播，不吞成 success。
// Force 沿 JS truthy 规则，仅影响生成候选；每 1000 个一批，错误保留已投递批次。
func (s *WorkerSidecar) HandleWorkerJob(ctx context.Context, job ports.QueuedJob) (domain.WorkerJobOutcome, error) {
	if job.Queue != "sidecar" || (job.Name != "SidecarQueueAll" && job.Name != "SidecarCheck") {
		return "", errors.New("unsupported worker sidecar job")
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	var data struct {
		ID    string `json:"id"`
		Force any    `json:"force"`
	}
	if err := json.Unmarshal(job.Data, &data); err != nil {
		return "", err
	}
	if job.Name == "SidecarQueueAll" {
		batch := make([]string, 0, 1000)
		for id, err := range s.store.WorkerSidecarAssets(ctx, workerPayloadTruthy(data.Force)) {
			if err != nil {
				return "", err
			}
			if err := ctx.Err(); err != nil {
				return "", err
			}
			batch = append(batch, id)
			if len(batch) == 1000 {
				if err := s.jobs.QueueWorkerSidecarChecks(ctx, batch); err != nil {
					return "", err
				}
				batch = make([]string, 0, 1000)
			}
		}
		if err := ctx.Err(); err != nil {
			return "", err
		}
		if len(batch) > 0 {
			if err := s.jobs.QueueWorkerSidecarChecks(ctx, batch); err != nil {
				return "", err
			}
		}
		return domain.WorkerJobSuccess, nil
	}
	asset, err := s.store.WorkerSidecarAsset(ctx, data.ID)
	if err != nil {
		return "", err
	}
	if asset == nil {
		return "", nil
	}
	candidates, previous := workerSidecarCandidates(*asset)
	var selected *string
	for _, candidate := range candidates {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		ok, err := s.files.WorkerSidecarReadable(ctx, candidate)
		if err != nil {
			return "", err
		}
		if ok {
			value := candidate
			selected = &value
			break
		}
	}
	if (selected == nil && previous == nil) || (selected != nil && previous != nil && *selected == *previous) {
		return domain.WorkerJobSkipped, nil
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if selected == nil {
		err = s.store.DeleteWorkerSidecars(ctx, data.ID)
	} else {
		err = s.store.SaveWorkerSidecar(ctx, data.ID, *selected)
	}
	if err != nil {
		return "", err
	}
	return domain.WorkerJobSuccess, nil
}
