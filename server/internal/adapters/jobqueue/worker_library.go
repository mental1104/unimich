package jobqueue

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/mental1104/immich/server/internal/ports"
	"github.com/redis/go-redis/v9"
	bullmq "github.com/taskforcesh/bullmq-go"
	"github.com/taskforcesh/bullmq-go/redisbackend"
	"sync"
)

// WorkerLibraryProducer 拥有原五个生产队列和一份Redis客户端；不启动消费者、不暂停或清空队列。
type WorkerLibraryProducer struct {
	library, background, sidecar, metadata, workflow *bullmq.Queue
	client                                           *redis.Client
}

// NewWorkerLibraryProducer 固定原名字/前缀与默认单次/完成移除，构造不写队列metadata；部分失败回收全部已建资源。
func NewWorkerLibraryProducer(addr, username, password string, db int) (*WorkerLibraryProducer, error) {
	client := newProducerRedisClient(addr, username, password, db, 4)
	queues := []*bullmq.Queue{}
	for _, name := range []string{"library", "backgroundTask", "sidecar", "metadataExtraction", "workflow"} {
		queue, err := bullmq.NewQueue(name, &bullmq.QueueOptions{Backend: redisbackend.New(redisbackend.Options{Client: client, Prefix: "immich_bull"}), SkipMetasUpdate: true, DefaultJobOptions: &bullmq.JobOptions{Attempts: bullmq.Int64(1), RemoveOnComplete: bullmq.RemoveAll()}})
		if err != nil {
			for _, created := range queues {
				_ = created.Close()
			}
			_ = client.Close()
			return nil, err
		}
		queues = append(queues, queue)
	}
	return &WorkerLibraryProducer{queues[0], queues[1], queues[2], queues[3], queues[4], client}, nil
}

// workerLibraryPayload 按原任务构造精确对象，空paths和规则数组保持[]；不把内部结构的无关键混入队列协议。
func workerLibraryPayload(job ports.WorkerLibraryDispatch) (any, error) {
	data := job.Data
	switch job.Name {
	case "LibraryDeleteCheck", "LibraryScanQueueAll":
		return struct{}{}, nil
	case "LibraryDelete", "LibrarySyncFilesQueueAll", "LibraryScanAssetsQueueAll":
		return struct {
			ID string `json:"id"`
		}{data.ID}, nil
	case "LibrarySyncFiles":
		if data.Paths == nil {
			data.Paths = []string{}
		}
		if data.DirectoryWatch != nil {
			scope := *data.DirectoryWatch
			if scope.Directories == nil {
				scope.Directories = []string{}
			}
			data.DirectoryWatch = &scope
		}
		return struct {
			LibraryID       string                             `json:"libraryId"`
			Paths           []string                           `json:"paths"`
			DirectoryWatch  *ports.WorkerLibraryDirectoryScope `json:"directoryWatch,omitempty"`
			ProgressCounter int                                `json:"progressCounter,omitempty"`
			TotalAssets     int                                `json:"totalAssets,omitempty"`
		}{data.LibraryID, data.Paths, data.DirectoryWatch, data.ProgressCounter, data.TotalAssets}, nil
	case "LibrarySyncAssets":
		if data.ImportPaths == nil {
			data.ImportPaths = []string{}
		}
		if data.ExclusionPatterns == nil {
			data.ExclusionPatterns = []string{}
		}
		if data.AssetIDs == nil {
			data.AssetIDs = []string{}
		}
		return struct {
			LibraryID          string   `json:"libraryId"`
			ImportPaths        []string `json:"importPaths"`
			ExclusionPatterns  []string `json:"exclusionPatterns"`
			AssetIDs           []string `json:"assetIds"`
			ProgressCounter    int      `json:"progressCounter"`
			TotalAssets        int      `json:"totalAssets"`
			FromDirectoryWatch bool     `json:"fromDirectoryWatch,omitempty"`
			ForceRefresh       bool     `json:"forceRefresh,omitempty"`
		}{data.LibraryID, data.ImportPaths, data.ExclusionPatterns, data.AssetIDs, data.ProgressCounter, data.TotalAssets, data.FromDirectoryWatch, data.ForceRefresh}, nil
	case "LibraryRemoveAsset":
		if data.Paths == nil {
			data.Paths = []string{}
		}
		return struct {
			LibraryID string   `json:"libraryId"`
			Paths     []string `json:"paths"`
		}{data.LibraryID, data.Paths}, nil
	}
	return nil, errors.New("unsupported worker library dispatch")
}

// QueueWorkerLibrary 一次原addBulk保留输入顺序和paused语义；SyncFiles为3次/5秒指数退避，其他默认单次。
func (s *WorkerLibraryProducer) QueueWorkerLibrary(ctx context.Context, jobs []ports.WorkerLibraryDispatch) error {
	if len(jobs) == 0 {
		return nil
	}
	specs := make([]bullmq.JobSpec, len(jobs))
	for i, job := range jobs {
		payload, err := workerLibraryPayload(job)
		if err != nil {
			return err
		}
		var options *bullmq.JobOptions
		if job.Name == "LibrarySyncFiles" {
			options = &bullmq.JobOptions{Attempts: bullmq.Int64(3), Backoff: &bullmq.Backoff{Type: "exponential", Delay: 5000}}
		}
		specs[i] = bullmq.JobSpec{Name: job.Name, Data: payload, Opts: options}
	}
	_, err := s.library.AddBulk(ctx, specs)
	return err
}

// QueueWorkerLibraryAssetDeletes 以原deleteOnDisk:false一次addBulk，不用FileDelete替代数据库清理链。
func (s *WorkerLibraryProducer) QueueWorkerLibraryAssetDeletes(ctx context.Context, ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	specs := make([]bullmq.JobSpec, len(ids))
	for i, id := range ids {
		specs[i] = bullmq.JobSpec{Name: "AssetDelete", Data: struct {
			ID           string `json:"id"`
			DeleteOnDisk bool   `json:"deleteOnDisk"`
		}{id, false}}
	}
	_, err := s.background.AddBulk(ctx, specs)
	return err
}

// QueueWorkerLibrarySidecars 保留source:upload和无稳定ID去重的原批次；不可直接替代为不带source的检查helper。
func (s *WorkerLibraryProducer) QueueWorkerLibrarySidecars(ctx context.Context, ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	specs := make([]bullmq.JobSpec, len(ids))
	for i, id := range ids {
		specs[i] = bullmq.JobSpec{Name: "SidecarCheck", Data: struct {
			ID     string `json:"id"`
			Source string `json:"source"`
		}{id, "upload"}}
	}
	_, err := s.sidecar.AddBulk(ctx, specs)
	return err
}

// QueueWorkerLibraryMetadata 对已准入ids并行生产原force:true稳定任务，优先级1，不添加assetType或source。
// 使用已有失败恢复原语，等待全部生产结束后返回首个错误；账本由应用先写入并负责失败标记。
func (s *WorkerLibraryProducer) QueueWorkerLibraryMetadata(ctx context.Context, ids []string) error {
	var pending sync.WaitGroup
	results := make(chan error, len(ids))
	for _, id := range ids {
		pending.Add(1)
		go func() {
			defer pending.Done()
			payload, err := json.Marshal(struct {
				ID    string `json:"id"`
				Force bool   `json:"force"`
			}{id, true})
			if err == nil {
				err = recoverMetadataPayload(ctx, s.metadata, id, json.RawMessage(payload), &bullmq.JobOptions{JobID: id, Priority: bullmq.Int64(1)})
			}
			results <- err
		}()
	}
	pending.Wait()
	close(results)
	for err := range results {
		if err != nil {
			return err
		}
	}
	return nil
}

// QueueWorkerLibraryWorkflows 保留原AssetCreate监听者的一次候选批次，不执行插件或按enabled过滤。
func (s *WorkerLibraryProducer) QueueWorkerLibraryWorkflows(ctx context.Context, ids []string, asset string) error {
	if len(ids) == 0 {
		return nil
	}
	specs := make([]bullmq.JobSpec, len(ids))
	for i, id := range ids {
		specs[i] = bullmq.JobSpec{Name: "WorkflowAssetTrigger", Data: struct {
			WorkflowID string `json:"workflowId"`
			AssetID    string `json:"assetId"`
			Trigger    string `json:"trigger"`
		}{id, asset, "AssetCreate"}}
	}
	_, err := s.workflow.AddBulk(ctx, specs)
	return err
}

// Close 只关闭本生产者资源；调用方先停止watch/任务，不清空、恢复或暂停真实队列。
func (s *WorkerLibraryProducer) Close() error {
	return errors.Join(s.library.Close(), s.background.Close(), s.sidecar.Close(), s.metadata.Close(), s.workflow.Close(), s.client.Close())
}

var _ ports.WorkerLibraryJobs = (*WorkerLibraryProducer)(nil)
var _ ports.WorkerLibraryWorkflowJobs = (*WorkerLibraryProducer)(nil)

// 附在本次执行的作业上，完成时自动移除，重试不复用旧标签。仅记录分类，不保存路径。
func (s *WorkerLibraryProducer) ReportLibrarySources(ctx context.Context, id string, sources []string) error {
	raw, err := json.Marshal(sources)
	if err != nil {
		return err
	}
	return s.client.Eval(ctx, `local n=redis.call("HGET",KEYS[1],"ats")
 if n then redis.call("HSET",KEYS[1],"librarySources:"..n,ARGV[1]) end
 return 1`, []string{"immich_bull:library:" + id}, raw).Err()
}
