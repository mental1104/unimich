package application

import (
	"bytes"
	"context"
	"errors"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

// libraryDirectoryAllowed 在ctx下验证root/import边界和所有组件的hidden/exclusion规则，根本身须为绝对路径。
func (s *WorkerLibrary) libraryDirectoryAllowed(ctx context.Context, library ports.WorkerLibrary, root, path string) (bool, error) {
	if !filepath.IsAbs(root) || !libraryWithin(root, path) {
		return false, nil
	}
	importRoot := ""
	for _, candidate := range library.ImportPaths {
		if libraryWithin(candidate, root) {
			importRoot = candidate
			break
		}
	}
	if importRoot == "" {
		return false, nil
	}
	current := path
	for current != importRoot && current != filepath.Dir(current) {
		if strings.HasPrefix(filepath.Base(current), ".") {
			return false, nil
		}
		for _, candidate := range []string{current, current + "/"} {
			excluded, err := s.matcher.MatchWorkerLibrary(ctx, candidate, library.ExclusionPatterns, true)
			if err != nil {
				return false, err
			}
			if excluded {
				return false, nil
			}
		}
		current = filepath.Dir(current)
	}
	return true, nil
}

// libraryDirectoryStat 只有ENOENT/ENOTDIR返回nil；权限、I/O、符号链接或非canonical路径都保留为错误。
func (s *WorkerLibrary) libraryDirectoryStat(ctx context.Context, path string) (*ports.WorkerLibraryStat, error) {
	stat, err := s.files.StatWorkerLibrary(ctx, path, false, true)
	if errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if stat.IsSymbolicLink {
		return nil, errors.New("Library directory watch found a symbolic link")
	}
	resolved, err := s.files.RealWorkerLibraryPath(ctx, path)
	if errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if resolved != path {
		return nil, errors.New("Library directory watch found a symbolic link")
	}
	return &stat, nil
}

// libraryUnique 保留原Set的插入顺序，不能用map遍历改变批次或路径归属顺序。
func libraryUnique(values []string) []string {
	result := []string{}
	seen := map[string]bool{}
	for _, value := range values {
		if !seen[value] {
			seen[value] = true
			result = append(result, value)
		}
	}
	return result
}

// libraryCheckDirectoryAssets 复用完整SyncAssets；force只用于明确文件变化事件，保留原进度和directory状态。
func (s *WorkerLibrary) libraryCheckDirectoryAssets(ctx context.Context, library ports.WorkerLibrary, ids []string, force bool) error {
	if len(ids) == 0 {
		return nil
	}
	_, err := s.librarySyncAssets(ctx, ports.WorkerLibraryJob{LibraryID: library.ID, ImportPaths: library.ImportPaths, ExclusionPatterns: library.ExclusionPatterns, AssetIDs: ids, FromDirectoryWatch: true, ForceRefresh: force, ProgressCounter: len(ids), TotalAssets: len(ids)})
	return err
}

// libraryDirectoryPaths 先按原显式事件刷新已有资产，再筛新并逐个lstat/realpath确认，最后进入真实导入流程。
func (s *WorkerLibrary) libraryDirectoryPaths(ctx context.Context, library ports.WorkerLibrary, paths []string, report func(map[string]string)) error {
	if report != nil {
		assets, err := s.store.WorkerLibraryWatchAssets(ctx, library.ID, paths)
		if err != nil {
			return err
		}
		ids, sources := s.libraryWatchRefresh(ctx, assets, paths)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		report(sources)
		if err = s.libraryCheckDirectoryAssets(ctx, library, ids, true); err != nil {
			return err
		}
	}
	candidates, err := s.store.FilterWorkerLibraryNewPaths(ctx, library.ID, paths)
	if err != nil {
		return err
	}
	fresh := []string{}
	for _, path := range candidates {
		stat, readErr := s.libraryDirectoryStat(ctx, path)
		if readErr != nil {
			return readErr
		}
		if stat != nil && stat.IsFile {
			fresh = append(fresh, path)
		}
	}
	if len(fresh) > 0 {
		_, err = s.libraryImport(ctx, ports.WorkerLibraryJob{LibraryID: library.ID, Paths: fresh})
		return err
	}
	return nil
}

// libraryDirectorySync 完成原scope守卫、128条显式路径/子树检查和已有资产复查；根失效不会把全库离线。
func (s *WorkerLibrary) libraryDirectorySync(ctx context.Context, jobID string, data ports.WorkerLibraryJob, scope ports.WorkerLibraryDirectoryScope) (domain.WorkerJobOutcome, error) {
	library, err := s.store.WorkerLibrary(ctx, data.LibraryID)
	if err != nil {
		return "", err
	}
	if !s.hasDirectoryRoot(scope.Root) || library == nil {
		return domain.WorkerJobSkipped, nil
	}
	allowed, err := s.libraryDirectoryAllowed(ctx, *library, scope.Root, scope.Root)
	if err != nil {
		return "", err
	}
	if !allowed {
		return domain.WorkerJobSkipped, nil
	}
	root, err := s.libraryDirectoryStat(ctx, scope.Root)
	if err != nil {
		return "", err
	}
	if root == nil || !root.IsDirectory {
		return domain.WorkerJobSkipped, nil
	}
	paths := []string{}
	for _, path := range libraryUnique(data.Paths) {
		if domain.MediaType(filepath.Ext(path)) == "" {
			continue
		}
		allowed, matchErr := s.libraryDirectoryAllowed(ctx, *library, scope.Root, path)
		if matchErr != nil {
			return "", matchErr
		}
		if allowed {
			paths = append(paths, path)
		}
	}
	// 面板只显示前 100 项，按原始位置报告，避免同名路径混淆。
	labels := make([]string, min(len(data.Paths), 100))
	report := func(sources map[string]string) {
		changed := false
		for i := range labels {
			if source := sources[data.Paths[i]]; source != "" {
				labels[i] = source
				changed = true
			}
		}
		if changed && jobID != "" {
			if err := s.jobs.ReportLibrarySources(ctx, jobID, labels); err != nil {
				libraryWarn("Library source reporting failed", err)
			}
		}
	}
	for offset := 0; offset < len(paths); offset += 128 {
		if err = s.libraryDirectoryPaths(ctx, *library, paths[offset:min(offset+128, len(paths))], report); err != nil {
			return "", err
		}
	}
	for _, directory := range libraryUnique(scope.Directories) {
		if s.options.ManualScanOnly && directory == scope.Root {
			continue
		}
		allowed, matchErr := s.libraryDirectoryAllowed(ctx, *library, scope.Root, directory)
		if matchErr != nil {
			return "", matchErr
		}
		if !allowed {
			continue
		}
		stat, readErr := s.libraryDirectoryStat(ctx, directory)
		if readErr != nil {
			return "", readErr
		}
		if stat != nil && stat.IsDirectory {
			for batch, walkErr := range s.files.WalkWorkerLibrary(ctx, []string{directory}, library.ExclusionPatterns, 128) {
				if walkErr != nil {
					return "", walkErr
				}
				if err = s.libraryDirectoryPaths(ctx, *library, batch, nil); err != nil {
					return "", err
				}
			}
		}
		ids, readErr := s.store.WorkerLibraryDirectoryAssets(ctx, library.ID, []string{}, &directory)
		if readErr != nil {
			return "", readErr
		}
		for offset := 0; offset < len(ids); offset += 128 {
			if err = s.libraryCheckDirectoryAssets(ctx, *library, ids[offset:min(offset+128, len(ids))], false); err != nil {
				return "", err
			}
		}
	}
	return domain.WorkerJobSuccess, nil
}

// 仅跳过已提交且文件身份、实际内容均一致的日期写入事件。任何不确定情况沿用原刷新逻辑。
func (s *WorkerLibrary) libraryWatchRefresh(ctx context.Context, assets []ports.LibraryWatchAsset, paths []string) ([]string, map[string]string) {
	sources := make(map[string]string, len(paths))
	for _, p := range paths {
		sources[p] = "first"
	}
	var ids []string
	for _, a := range assets {
		if s.matchesTimelineWrite(ctx, a) {
			sources[a.Path] = "internal"
			continue
		}
		sources[a.Path] = "external"
		ids = append(ids, a.ID)
	}
	if skipped := len(assets) - len(ids); skipped > 0 {
		slog.Info("Library watch verified timeline writes", "skipped", skipped)
	}
	return ids, sources
}

func (s *WorkerLibrary) matchesTimelineWrite(ctx context.Context, a ports.LibraryWatchAsset) bool {
	if a.Signature == "" || len(a.Checksum) != 20 {
		return false
	}
	stat, err := s.libraryDirectoryStat(ctx, a.Path)
	if err != nil || stat == nil || !stat.IsFile || stat.Size > 64*1024*1024 || stat.Signature != a.Signature {
		return false
	}
	sum, err := s.files.HashWorkerLibrary(ctx, a.Path)
	if err != nil || !bytes.Equal(sum, a.Checksum) {
		return false
	}
	after, err := s.libraryDirectoryStat(ctx, a.Path)
	return err == nil && after != nil && after.Signature == a.Signature
}
