package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mental1104/immich/server/go-api/internal/adapters/postgres"
	"github.com/mental1104/immich/server/go-api/internal/adapters/storage"
	"github.com/mental1104/immich/server/go-api/internal/application"
	"github.com/mental1104/immich/server/go-api/internal/domain"
	"os"
	"path/filepath"
	"time"
)

// auditRecord 只在操作员私有文件保存版本证据；不包含 EXIF、恢复配方或连接凭据。
type auditRecord struct {
	Type                                                string `json:"type"`
	AssetID, UserID, UpdateID, Path, Signature, Failure string
	Evidence                                            domain.ContentEvidence
}

// audit 在 ctx 下顺序核验所有旧资产，pool 必须以 default_transaction_read_only=on 连接。
// location 为已有媒体根，report 必须是不存在的绝对私有路径；输出摘要不代表已启用或可直接删除旧文件。
func audit(ctx context.Context, pool *pgxpool.Pool, location, report string) (application.ContentInventorySummary, error) {
	var summary application.ContentInventorySummary
	if !filepath.IsAbs(report) {
		return summary, errors.New("Absolute audit report required")
	}
	var readOnly string
	if err := pool.QueryRow(ctx, `SHOW default_transaction_read_only`).Scan(&readOnly); err != nil || readOnly != "on" {
		return summary, errors.New("Read-only audit connection required")
	}
	file, err := os.OpenFile(report, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return summary, err
	}
	defer file.Close()
	if err = file.Chmod(0600); err != nil {
		return summary, err
	}
	files, err := storage.NewContentFiles(location)
	if err != nil {
		return summary, err
	}
	defer files.Close()
	catalog := postgres.NewContentCatalog(pool)
	hash := sha256.New()
	writer := json.NewEncoder(file)
	if err = writer.Encode(struct {
		Type    string    `json:"type"`
		Version int       `json:"version"`
		Started time.Time `json:"started"`
	}{"read-only-content-audit", domain.ContentFingerprintVersion, time.Now().UTC()}); err != nil {
		return summary, err
	}
	after := "00000000-0000-0000-0000-000000000000"
	for {
		page, cause := catalog.AuditSources(ctx, after, 100)
		if cause != nil {
			return summary, cause
		}
		if len(page) == 0 {
			break
		}
		for _, source := range page {
			if source.ID <= after {
				return summary, errors.New("Audit cursor did not advance")
			}
			record, cause := files.InspectInventory(ctx, source)
			if cause != nil {
				return summary, cause
			}
			record.Evidence.Recovery = nil
			raw, cause := json.Marshal(auditRecord{Type: "asset", AssetID: source.ID, UserID: source.UserID, UpdateID: source.UpdateID, Path: source.Path, Signature: record.Signature, Failure: record.Failure, Evidence: record.Evidence})
			if cause != nil {
				return summary, cause
			}
			raw = append(raw, '\n')
			if _, cause = file.Write(raw); cause != nil {
				return summary, cause
			}
			_, _ = hash.Write(raw)
			summary.Scanned++
			if record.Failure != "" {
				summary.Failed++
			} else {
				summary.Verified++
			}
			after = source.ID
		}
		if err = file.Sync(); err != nil {
			return summary, err
		}
		// 仅进度计数进入运行日志，任何私有路径、摘要和资产 ID 都只留在受保护的报告中。
		_, _ = fmt.Fprintf(os.Stdout, "{\"kind\":\"content-audit-progress\",\"scanned\":%d,\"verified\":%d,\"failed\":%d}\n", summary.Scanned, summary.Verified, summary.Failed)
	}
	summary.Pending = summary.Failed
	if err = writer.Encode(struct {
		Type    string                              `json:"type"`
		Summary application.ContentInventorySummary `json:"summary"`
		SHA256  string                              `json:"sha256"`
	}{"complete", summary, hex.EncodeToString(hash.Sum(nil))}); err != nil {
		return summary, err
	}
	return summary, file.Sync()
}
