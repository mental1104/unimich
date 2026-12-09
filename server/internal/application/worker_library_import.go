package application

import (
	"context"
	"crypto/sha1"
	"errors"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// libraryContentChecksum 在ctx和原300秒hash上限下读取实际SHA1，再用原30秒stat检查size/mtime稳定性。
func (s *WorkerLibrary) libraryContentChecksum(ctx context.Context, path string, before ports.WorkerLibraryStat) ([]byte, error) {
	current, cancel := context.WithTimeout(ctx, 300*time.Second)
	defer cancel()
	checksum, err := s.files.HashWorkerLibrary(current, path)
	if err != nil {
		return nil, err
	}
	after, err := s.files.StatWorkerLibrary(ctx, path, true, true)
	if err != nil {
		return nil, err
	}
	if before.Size != after.Size || before.MtimeMS != after.MtimeMS {
		return nil, errors.New("External file changed while hashing")
	}
	return checksum, nil
}

// libraryPrepare 只读准备外部文件，路径SHA1与mtime身份沿原语义；INSV或超过3GiB视频返回nil供后续扫描再次发现。
func (s *WorkerLibrary) libraryPrepare(ctx context.Context, path, owner, library string) (*ports.WorkerLibraryImport, error) {
	normalized := filepath.Clean(path)
	if strings.HasSuffix(path, "/") && normalized != "/" {
		normalized += "/"
	}
	extension := strings.ToLower(filepath.Ext(strings.TrimRight(normalized, "/")))
	if extension == ".insv" {
		return nil, nil
	}
	stat, err := s.files.StatWorkerLibrary(ctx, normalized, true, true)
	if err != nil {
		return nil, err
	}
	kind := domain.MediaType(extension)
	if kind == "VIDEO" && stat.Size > 3*1024*1024*1024 {
		return nil, nil
	}
	if kind != "VIDEO" {
		kind = "IMAGE"
	}
	checksum := sha1.Sum([]byte("path:" + normalized))
	var content []byte
	fingerprint, err := s.libraryFingerprint(library)
	if err != nil {
		return nil, err
	}
	if fingerprint {
		content, err = s.libraryContentChecksum(ctx, normalized, stat)
		if err != nil {
			return nil, err
		}
	}
	return &ports.WorkerLibraryImport{OwnerID: owner, LibraryID: library, OriginalPath: normalized, OriginalFileName: filepath.Base(normalized), Type: kind, Checksum: checksum[:], ContentChecksum: content, ModifiedAt: time.UnixMilli(int64(stat.DateMS)).UTC()}, nil
}

// libraryImport 保留原目标库单文件扇出、普通坏文件继续、目标库坏文件撤销旧指纹并失败及发布后的独立事件/生产。
func (s *WorkerLibrary) libraryImport(ctx context.Context, data ports.WorkerLibraryJob) (domain.WorkerJobOutcome, error) {
	library, err := s.store.WorkerLibrary(ctx, data.LibraryID)
	if err != nil {
		return "", err
	}
	if library == nil || library.DeletedAt != nil {
		return domain.WorkerJobFailed, nil
	}
	backup, err := s.backup()
	if err != nil {
		return "", err
	}
	target := backup != nil && *backup == data.LibraryID
	if target && len(data.Paths) > 1 {
		jobs := make([]ports.WorkerLibraryDispatch, len(data.Paths))
		for i, path := range data.Paths {
			jobs[i] = ports.WorkerLibraryDispatch{Name: "LibrarySyncFiles", Data: ports.WorkerLibraryJob{LibraryID: data.LibraryID, Paths: []string{path}}}
		}
		if err = s.jobs.QueueWorkerLibrary(ctx, jobs); err != nil {
			return "", err
		}
		return domain.WorkerJobSuccess, nil
	}
	imports := []ports.WorkerLibraryImport{}
	var mutex sync.Mutex
	err = libraryEach(ctx, data.Paths, func(path string) error {
		asset, prepareErr := s.libraryPrepare(ctx, path, library.OwnerID, data.LibraryID)
		if prepareErr == nil {
			if asset != nil {
				mutex.Lock()
				imports = append(imports, *asset)
				mutex.Unlock()
			}
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		libraryWarn("Library import processing failed", prepareErr)
		current, configErr := s.backup()
		if configErr != nil {
			return configErr
		}
		if current != nil && *current == data.LibraryID {
			existing, readErr := s.store.WorkerLibraryPathAsset(ctx, data.LibraryID, path)
			if readErr != nil {
				return readErr
			}
			if existing != nil && existing.ContentChecksum != nil {
				if clearErr := s.store.SetWorkerLibraryAssetChecksum(ctx, existing.ID, nil); clearErr != nil {
					return clearErr
				}
			}
			return prepareErr
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	backup, err = s.backup()
	if err != nil {
		return "", err
	}
	target = backup != nil && *backup == data.LibraryID
	publication, err := s.store.PublishWorkerLibraryAssets(ctx, imports, target)
	if err != nil {
		return "", err
	}
	if err = s.libraryQueueMetadata(ctx, publication.Updated); err != nil {
		return "", err
	}
	actions := make([]func() error, len(publication.Created))
	for i, id := range publication.Created {
		actions[i] = func() error { return s.events.WorkerLibraryAssetCreated(ctx, library.OwnerID, id) }
	}
	if err = libraryParallel(actions); err != nil {
		return "", err
	}
	ids := append(append([]string{}, publication.Created...), publication.Present...)
	if err = s.jobs.QueueWorkerLibrarySidecars(ctx, ids); err != nil {
		return "", err
	}
	return domain.WorkerJobSuccess, nil
}
