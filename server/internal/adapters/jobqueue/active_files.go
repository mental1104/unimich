package jobqueue

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/mental1104/immich/server/internal/ports"
	"os"
)

// 单次只读快照，避免先取 active ID 再查到已完成或转入重试的作业。只读前 101 条用于判断截断。
const activeFileSnapshot = `
local items={}
for _,id in ipairs(redis.call("LRANGE",KEYS[1],0,100)) do
 local key=ARGV[1]..id
 table.insert(items,redis.call("HGET",key,"name") or "")
 table.insert(items,redis.call("HGET",key,ARGV[2]) or "")
 local sources=""
 if ARGV[1]=="immich_bull:library:" then
 local n=redis.call("HGET",key,"ats")
 if n then sources=redis.call("HGET",key,"librarySources:"..n) or "" end
 end
 table.insert(items,sources)
end
return items`

func (s *ManualJobs) ActiveFileJobs(ctx context.Context, node string) ([]ports.QueuedJob, error) {
	names := []string{node}
	switch node {
	case "metadataExtraction":
		names = []string{node, "videoMetadataExtraction", "sidecar"}
	case "timeline":
		names = []string{timelineDateQueueName}
	case "fingerprints":
		index := contentInventoryQueue
		if os.Getenv("IMMICH_FORK_CONTENT_INVENTORY_ORDERED") == "true" {
			index = "fork-content-inventory-v2"
		}
		names = []string{iphonePreparationName, index}
	case "scan", "watch":
		names = []string{"library"}
	case "library", "thumbnailGeneration", "nikonPairing", "smartSearch", "duplicateDetection", "faceDetection", "facialRecognition", "ocr":
	default:
		return nil, errors.New("unsupported active file node")
	}
	var jobs []ports.QueuedJob
	for _, name := range names {
		prefix := "immich_bull:" + name + ":"
		field := "data"
		if node == "fingerprints" {
			field = "progress"
		}
		rows, err := s.client.EvalRO(ctx, activeFileSnapshot, []string{prefix + "active"}, prefix, field).StringSlice()
		if err != nil {
			return nil, err
		}
		for i := 0; i < len(rows); i += 3 {
			job := ports.QueuedJob{Queue: name, Name: rows[i], Data: []byte(rows[i+1])}
			if rows[i+2] != "" {
				_ = json.Unmarshal([]byte(rows[i+2]), &job.LibrarySources)
			}
			if name == iphonePreparationName {
				job.Name = "PhoneFingerprint"
			}
			jobs = append(jobs, job)
		}
	}
	return jobs, nil
}
