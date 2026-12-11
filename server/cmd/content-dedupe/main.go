// content-dedupe 显式维护历史照片的相同物理数据块；默认只读计划，绝不删除或改写原片字节。
package main

import (
	"bufio"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mental1104/immich/server/internal/adapters/storage"
	"github.com/mental1104/immich/server/internal/config"
)

type candidate struct {
	Path   string
	Digest []byte
}
type summary struct {
	Candidates, Shared, AlreadyShared, SkippedSmall, SkippedCrossVolume, Failed int
	KernelComparedBytes                                                         uint64
	Apply                                                                       bool
}

func main() {
	apply := flag.Bool("apply", false, "Share identical Btrfs ranges; otherwise plan only")
	limit := flag.Int("limit", 100, "Maximum file pairs per run (1-10000)")
	journal := flag.String("journal", "", "Required private recovery journal for apply")
	mappingFile := flag.String("path-map", "", "Private verified media mount map for native NAS execution")
	resume := flag.Bool("resume", false, "Resume the existing private journal")
	flag.Parse()
	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()
	out, err := run(ctx, *apply, *limit, *journal, *resume, *mappingFile)
	_ = json.NewEncoder(os.Stdout).Encode(out)
	if err != nil {
		fmt.Fprintln(os.Stderr, "Photo extent dedupe incomplete; journal retained")
		os.Exit(1)
	}
}

// run 只读现有索引，按实际完整摘要分组；配方源、离线项及已绑定版本不作为历史原片处理。
// FIDEDUPERANGE 自身再次比较实际字节并串行锁定内核范围；未知或跨卷目标保持原样，记录失败。
func run(ctx context.Context, apply bool, limit int, journal string, resume bool, mappingFile string) (summary, error) {
	out := summary{Apply: apply}
	if limit < 1 || limit > 10000 {
		return out, errors.New("Invalid pair limit")
	}
	maps, err := loadMappings(mappingFile)
	if err != nil {
		return out, err
	}
	completed := map[string]bool{}
	var receipt *os.File
	if apply || journal != "" {
		if !filepath.IsAbs(journal) {
			return out, errors.New("Private journal required")
		}
		info, err := os.Stat(filepath.Dir(journal))
		if err != nil || info.Mode().Perm() != 0700 {
			return out, errors.New("Private journal directory required")
		}
		flags := os.O_CREATE | os.O_EXCL | os.O_RDWR | syscall.O_NOFOLLOW
		if resume {
			flags = os.O_RDWR | os.O_APPEND | syscall.O_NOFOLLOW
		}
		receipt, err = os.OpenFile(journal, flags, 0600)
		if err != nil {
			return out, err
		}
		defer receipt.Close()
		if err = syscall.Flock(int(receipt.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
			return out, errors.New("Dedupe journal is already in use")
		}
		info, err = receipt.Stat()
		if err != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0600 {
			return out, errors.New("Private regular journal required")
		}
		if resume {
			scanner := bufio.NewScanner(receipt)
			scanner.Buffer(make([]byte, 4096), 1024*1024)
			for scanner.Scan() {
				var entry struct {
					State, Target string
					Digest        []byte
				}
				if err = json.Unmarshal(scanner.Bytes(), &entry); err != nil {
					return out, err
				}
				if entry.State == "shared" || entry.State == "already-shared" {
					completed[entry.Target+hex.EncodeToString(entry.Digest)] = true
				}
			}
			if err = scanner.Err(); err != nil {
				return out, err
			}
		}
	}
	cfg, err := config.Load()
	if err != nil {
		return out, err
	}
	pg, err := pgxpool.ParseConfig("")
	if err != nil {
		return out, err
	}
	pg.ConnConfig.Host, pg.ConnConfig.Port = cfg.DBHost, cfg.DBPort
	pg.ConnConfig.User, pg.ConnConfig.Password, pg.ConnConfig.Database = cfg.DBUser, cfg.DBPassword, cfg.DBName
	pg.ConnConfig.TLSConfig, pg.ConnConfig.Fallbacks = nil, nil
	pg.ConnConfig.RuntimeParams["default_transaction_read_only"] = "on"
	pg.MaxConns = 1
	pg.ConnConfig.ConnectTimeout = 10 * time.Second
	pg.ConnConfig.RuntimeParams["statement_timeout"] = "30000"
	pool, err := pgxpool.NewWithConfig(ctx, pg)
	if err != nil {
		return out, err
	}
	defer pool.Close()
	rows, err := pool.Query(ctx, `WITH sources AS (SELECT DISTINCT i."fileSHA256" AS sha,i.signature::jsonb->>'path' AS path FROM asset a JOIN fork_content_index i ON i."assetId"=a.id AND i."fingerprintVersion"=1 WHERE a.type='IMAGE' AND a."backupMetadata" IS NULL AND i.status='ready' AND i.signature::jsonb->>'path'=a."originalPath" AND NOT EXISTS(SELECT 1 FROM fork_asset_version v WHERE v."assetId"=a.id AND v.current)) SELECT sha,path FROM (SELECT sha,path,count(*) OVER(PARTITION BY sha) AS copies FROM sources) counted WHERE copies>1 ORDER BY sha,path LIMIT 500001`)
	if err != nil {
		return out, err
	}
	var sources []candidate
	for rows.Next() {
		var c candidate
		if err = rows.Scan(&c.Digest, &c.Path); err != nil {
			rows.Close()
			return out, err
		}
		if len(c.Digest) == 32 && filepath.IsAbs(c.Path) {
			sources = append(sources, c)
		}
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return out, err
	}
	if len(sources) > 500000 {
		return out, errors.New("Dedupe plan too large")
	}
	var source candidate
	lastCause := ""
	representatives := map[string]candidate{}
	record := func(state string, c candidate) error {
		if receipt == nil {
			return nil
		}
		if err := json.NewEncoder(receipt).Encode(struct {
			State, Source, Target string
			Failure               string
			Digest                []byte
		}{state, source.Path, c.Path, lastCause, c.Digest}); err != nil {
			return err
		}
		return receipt.Sync()
	}
	for _, c := range sources {
		if err = ctx.Err(); err != nil {
			return out, err
		}
		targetPath, pathError := mappedPath(c.Path, maps)
		if pathError != nil {
			out.Failed++
			continue
		}
		info, cause := os.Lstat(targetPath)
		if cause != nil || !info.Mode().IsRegular() {
			out.Failed++
			continue
		}
		if info.Size() < 4096 {
			out.SkippedSmall++
			continue
		}
		raw, ok := info.Sys().(*syscall.Stat_t)
		if !ok {
			return out, errors.New("Filesystem identity unavailable")
		}
		_ = raw // Btrfs subvolumes may have different st_dev; the kernel decides cross-filesystem support.
		key := hex.EncodeToString(c.Digest)
		var exists bool
		source, exists = representatives[key]
		if !exists {
			representatives[key] = c
			continue
		}
		if completed[c.Path+hex.EncodeToString(c.Digest)] {
			continue
		}
		if out.Candidates >= limit {
			break
		}
		out.Candidates++
		lastCause = ""
		if !apply {
			if err = record("candidate", c); err != nil {
				return out, err
			}
			continue
		}
		sourcePath, pathError := mappedPath(source.Path, maps)
		if pathError != nil {
			out.Failed++
			continue
		}
		a, ae := os.Stat(sourcePath)
		b, be := os.Stat(targetPath)
		if ae == nil && be == nil && os.SameFile(a, b) {
			out.AlreadyShared++
			if err = record("already-shared", c); err != nil {
				return out, err
			}
			continue
		}
		if err = record("planned", c); err != nil {
			return out, err
		}
		n, cause := storage.ShareIdenticalFileRanges(ctx, sourcePath, targetPath, c.Digest)
		out.KernelComparedBytes += n
		state := "shared"
		if errors.Is(cause, syscall.EXDEV) {
			out.SkippedCrossVolume++
			representatives[key] = c
			state = "different-filesystem"
		} else if cause != nil {
			out.Failed++
			state = "unchanged-or-partially-shared"
			lastCause = cause.Error()
		} else {
			out.Shared++
		}
		if err = record(state, c); err != nil {
			return out, err
		}
		if ctx.Err() != nil {
			return out, ctx.Err()
		}
	}
	if out.Failed > 0 {
		return out, errors.New("Some ranges were not shared")
	}
	return out, nil
}
