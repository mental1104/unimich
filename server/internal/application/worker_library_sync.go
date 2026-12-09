package application

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
)

// libraryCachedHash 逐字段保留原严格类型比较；无效published不影响仍可复用的真实size/mtime/hash。
func libraryCachedHash(raw json.RawMessage, stat ports.WorkerLibraryStat, publish bool) (string, bool, bool, bool) {
	var value map[string]json.RawMessage
	if json.Unmarshal(raw, &value) != nil {
		return "", false, false, false
	}
	var sha string
	var size, mtime float64
	valid := json.Unmarshal(value["sha1"], &sha) == nil && len(sha) == 40 && sha == string(bytes.ToLower([]byte(sha)))
	if _, err := hex.DecodeString(sha); err != nil {
		valid = false
	}
	if json.Unmarshal(value["size"], &size) != nil || json.Unmarshal(value["mtimeMs"], &mtime) != nil || bytes.Equal(value["size"], []byte("null")) || bytes.Equal(value["mtimeMs"], []byte("null")) {
		valid = false
	}
	valid = valid && size == float64(stat.Size) && mtime == stat.MtimeMS
	var flag any
	_ = json.Unmarshal(value["published"], &flag)
	published, typed := flag.(bool)
	return sha, valid, typed && published == publish, typed && published
}

// libraryIndexContent 按原顺序读取每个active外部源，稳定后写缓存；可选hash错误只警告，取消仍停止后续写入。
func (s *WorkerLibrary) libraryIndexContent(ctx context.Context, assets []ports.WorkerLibraryAsset, stats []*ports.WorkerLibraryStat) error {
	if !s.options.ContentHashIndex {
		return nil
	}
	ids := make([]string, len(assets))
	for i, asset := range assets {
		ids[i] = asset.ID
	}
	cache, err := s.store.WorkerLibraryContentHashes(ctx, ids)
	if err != nil {
		return err
	}
	for i, asset := range assets {
		stat := stats[i]
		if asset.LibraryID == nil || stat == nil || asset.Status != "active" {
			continue
		}
		sha, reusable, matching, previousPublished := libraryCachedHash(cache[asset.ID], *stat, s.options.ContentHashPublish)
		if reusable && matching {
			continue
		}
		err := func() error {
			if !reusable {
				checksum, hashErr := s.files.HashWorkerLibrary(ctx, asset.OriginalPath)
				if hashErr != nil {
					return hashErr
				}
				sha = hex.EncodeToString(checksum)
			}
			after, statErr := s.files.StatWorkerLibrary(ctx, asset.OriginalPath, true, false)
			if statErr != nil {
				return statErr
			}
			if after.Size != stat.Size || after.MtimeMS != stat.MtimeMS {
				return nil
			}
			raw, marshalErr := json.Marshal(struct {
				SHA1      string  `json:"sha1"`
				Size      int64   `json:"size"`
				MtimeMS   float64 `json:"mtimeMs"`
				Published bool    `json:"published"`
			}{sha, stat.Size, stat.MtimeMS, s.options.ContentHashPublish})
			if marshalErr != nil {
				return marshalErr
			}
			if writeErr := s.store.SaveWorkerLibraryContentHash(ctx, asset.ID, raw); writeErr != nil {
				return writeErr
			}
			if s.options.ContentHashPublish || previousPublished {
				now := s.libraryNow()
				return s.store.PatchWorkerLibraryAssets(ctx, []string{asset.ID}, ports.WorkerLibraryPatch{UpdatedAt: &now})
			}
			return nil
		}()
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			libraryWarn("External content hashing failed", err)
		}
	}
	return ctx.Err()
}

// librarySyncAction 保留原四个状态分支顺序：缺文件先offline；已有offline先检查恢复，再看force/mtime。
func librarySyncAction(asset ports.WorkerLibraryAsset, stat *ports.WorkerLibraryStat, force bool) string {
	if stat == nil {
		if asset.IsOffline {
			return "none"
		}
		return "offline"
	}
	if asset.IsOffline && asset.Status != "deleted" {
		return "check"
	}
	if force || stat.DateMS != asset.FileModifiedMS {
		return "update"
	}
	return "none"
}

// librarySyncAssets 先读取实际stat/可选hash，再逐项撤销或发布指纹，最后并行提交原四类offline/online更新与sidecar。
func (s *WorkerLibrary) librarySyncAssets(ctx context.Context, data ports.WorkerLibraryJob) (domain.WorkerJobOutcome, error) {
	assets, err := s.store.WorkerLibrarySyncAssets(ctx, data.AssetIDs)
	if err != nil {
		return "", err
	}
	stats := make([]*ports.WorkerLibraryStat, len(assets))
	indices := make([]int, len(assets))
	for i := range indices {
		indices[i] = i
	}
	err = libraryEach(ctx, indices, func(i int) error {
		if data.FromDirectoryWatch {
			stat, readErr := s.libraryDirectoryStat(ctx, assets[i].OriginalPath)
			stats[i] = stat
			return readErr
		}
		stat, readErr := s.files.StatWorkerLibrary(ctx, assets[i].OriginalPath, true, false)
		if readErr == nil {
			stats[i] = &stat
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	if err = s.libraryIndexContent(ctx, assets, stats); err != nil {
		return "", err
	}
	offline, trashedOffline, online, trashedOnline, update := []string{}, []string{}, []string{}, []string{}, []string{}
	for i, asset := range assets {
		stat := stats[i]
		action := librarySyncAction(asset, stat, data.ForceRefresh)
		fingerprint, fingerprintErr := s.libraryFingerprint(data.LibraryID)
		if fingerprintErr != nil {
			return "", fingerprintErr
		}
		if !fingerprint && asset.ContentChecksum != nil && (stat == nil || action == "update") {
			if err = s.store.SetWorkerLibraryAssetChecksum(ctx, asset.ID, nil); err != nil {
				return "", err
			}
		}
		if fingerprint {
			accessible := stat != nil && asset.Status != "deleted"
			inside := false
			for _, root := range data.ImportPaths {
				if libraryWithin(root, asset.OriginalPath) {
					inside = true
					break
				}
			}
			accessible = accessible && inside
			if accessible {
				for _, pattern := range data.ExclusionPatterns {
					matches, matchErr := s.matcher.MatchWorkerLibrary(ctx, asset.OriginalPath, []string{pattern}, false)
					if matchErr != nil {
						return "", matchErr
					}
					if matches {
						accessible = false
						break
					}
				}
			}
			if !accessible {
				if asset.ContentChecksum != nil {
					if err = s.store.SetWorkerLibraryAssetChecksum(ctx, asset.ID, nil); err != nil {
						return "", err
					}
				}
			} else if asset.ContentChecksum == nil || action == "update" {
				if err = s.store.SetWorkerLibraryAssetChecksum(ctx, asset.ID, nil); err != nil {
					return "", err
				}
				checksum, hashErr := s.libraryContentChecksum(ctx, asset.OriginalPath, *stat)
				if hashErr != nil {
					return "", hashErr
				}
				if err = s.store.SetWorkerLibraryAssetChecksum(ctx, asset.ID, checksum); err != nil {
					return "", err
				}
			}
		}
		switch action {
		case "offline":
			if asset.Status == "trashed" {
				trashedOffline = append(trashedOffline, asset.ID)
			} else {
				offline = append(offline, asset.ID)
			}
		case "update":
			update = append(update, asset.ID)
		case "check":
			inside, matchErr := s.inLibrary(ctx, data.ImportPaths, data.ExclusionPatterns, asset.OriginalPath)
			if matchErr != nil {
				return "", matchErr
			}
			if inside {
				if asset.Status == "trashed" {
					trashedOnline = append(trashedOnline, asset.ID)
				} else {
					online = append(online, asset.ID)
					if data.FromDirectoryWatch {
						update = append(update, asset.ID)
					}
				}
			}
		}
	}
	yes, no := true, false
	actions := []func() error{}
	if len(offline) > 0 {
		now := s.libraryNow()
		actions = append(actions, func() error {
			return s.store.PatchWorkerLibraryAssets(ctx, offline, ports.WorkerLibraryPatch{Offline: &yes, SetDeletedAt: true, DeletedAt: &now})
		})
	}
	if len(trashedOffline) > 0 {
		actions = append(actions, func() error {
			return s.store.PatchWorkerLibraryAssets(ctx, trashedOffline, ports.WorkerLibraryPatch{Offline: &yes})
		})
	}
	if len(online) > 0 {
		actions = append(actions, func() error {
			return s.store.PatchWorkerLibraryAssets(ctx, online, ports.WorkerLibraryPatch{Offline: &no, SetDeletedAt: true})
		})
	}
	if len(trashedOnline) > 0 {
		actions = append(actions, func() error {
			return s.store.PatchWorkerLibraryAssets(ctx, trashedOnline, ports.WorkerLibraryPatch{Offline: &no})
		})
	}
	if len(update) > 0 {
		actions = append(actions, func() error { return s.jobs.QueueWorkerLibrarySidecars(ctx, update) })
	}
	if err = libraryParallel(actions); err != nil {
		return "", err
	}
	return domain.WorkerJobSuccess, nil
}
