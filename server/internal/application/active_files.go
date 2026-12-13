package application

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
	"path"
	"regexp"
	"strings"
)

var activeFileID = regexp.MustCompile(`(?i)^[a-f0-9]{8}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{12}$`)

type ActiveFile struct {
	Source  string `json:"source,omitempty"`
	Name    string `json:"name"`
	Batch   bool   `json:"batch,omitempty"`
	Sidecar bool   `json:"sidecar,omitempty"`
}
type ActiveFiles struct {
	Files      []ActiveFile `json:"files"`
	Unresolved int          `json:"unresolved"`
	Truncated  bool         `json:"truncated"`
}
type activeFileSource interface {
	ActiveFileJobs(context.Context, string) ([]ports.QueuedJob, error)
}
type activeFileReader interface {
	ActiveFileNames(context.Context, []string, bool) (map[string]string, error)
}

func (s *ManualJobs) ActiveFiles(ctx context.Context, node string) (ActiveFiles, error) {
	switch node {
	case "library", "scan", "watch", "metadataExtraction", "timeline", "fingerprints", "thumbnailGeneration", "nikonPairing", "smartSearch", "duplicateDetection", "faceDetection", "facialRecognition", "ocr":
	default:
		return ActiveFiles{}, fault(domain.Invalid, "Invalid pipeline node")
	}
	source, ok := s.producer.(activeFileSource)
	reader, readOK := s.progress.(activeFileReader)
	if !ok || !readOK {
		return ActiveFiles{}, errors.New("active file reader unavailable")
	}
	jobs, err := source.ActiveFileJobs(ctx, node)
	if err != nil {
		return ActiveFiles{}, err
	}
	return resolveActiveFiles(ctx, node, jobs, reader)
}

// 不把批量任务的范围边界、人物 ID、库 ID 或排队项当作单文件。只输出文件名。
func resolveActiveFiles(ctx context.Context, node string, jobs []ports.QueuedJob, reader activeFileReader) (ActiveFiles, error) {
	out := ActiveFiles{Files: []ActiveFile{}}
	const limit = 100
	var ids []string
	var positions []int
	for i, job := range jobs {
		if i >= limit {
			out.Truncated = true
			break
		}
		var data struct {
			ID, CurrentAssetID string
			Paths, AssetIDs    []string
			DirectoryWatch     *json.RawMessage
			FromDirectoryWatch bool
		}
		if json.Unmarshal(job.Data, &data) != nil {
			out.Unresolved++
			continue
		}
		watch := data.DirectoryWatch != nil || data.FromDirectoryWatch
		if (node == "watch" && !watch) || (node == "scan" && watch) {
			continue
		}
		var refs, paths []string
		batch := false
		switch job.Name {
		case "LibrarySyncFiles", "LibraryRemoveAsset":
			paths = data.Paths
			batch = true
		case "LibrarySyncAssets":
			refs = data.AssetIDs
			batch = true
		case "SidecarCheck", "SidecarWrite", "FacialRecognition", "freeze-date":
			refs = []string{data.ID}
		case "PhoneFingerprint":
			refs = []string{data.CurrentAssetID}
			batch = true
		default:
			if ref, ok, err := workerTaskReference(job); err == nil && ok {
				refs = []string{ref.AssetID}
			}
		}
		if len(refs)+len(paths) == 0 {
			out.Unresolved++
			continue
		}
		for index, p := range paths {
			if len(out.Files) >= limit {
				out.Truncated = true
				break
			}
			source := ""
			if job.Name == "LibrarySyncFiles" {
				source = "scan"
				if watch {
					source = "watch"
					if index < len(job.LibrarySources) {
						switch job.LibrarySources[index] {
						case "internal", "external", "first":
							source = job.LibrarySources[index]
						}
					}
				}
			}
			out.Files = append(out.Files, ActiveFile{Name: p, Batch: batch, Source: source})
		}
		for _, id := range refs {
			if len(out.Files) >= limit {
				out.Truncated = true
				break
			}
			if !activeFileID.MatchString(id) {
				out.Unresolved++
				continue
			}
			ids = append(ids, strings.ToLower(id))
			positions = append(positions, len(out.Files))
			out.Files = append(out.Files, ActiveFile{Batch: batch, Sidecar: job.Queue == "sidecar"})
		}
	}
	if len(ids) > 0 {
		names, err := reader.ActiveFileNames(ctx, ids, node == "facialRecognition")
		if err != nil {
			return ActiveFiles{}, err
		}
		for i, id := range ids {
			out.Files[positions[i]].Name = names[id]
		}
	}
	files := out.Files[:0]
	for _, file := range out.Files {
		file.Name = path.Base(strings.ReplaceAll(file.Name, "\\", "/"))
		if file.Name == "." || file.Name == ".." || file.Name == "/" {
			out.Unresolved++
			continue
		}
		files = append(files, file)
	}
	out.Files = files
	return out, nil
}
