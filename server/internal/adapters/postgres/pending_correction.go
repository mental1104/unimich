//go:build linux

package postgres

import (
	"bytes"
	"context"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"path"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/mental1104/immich/server/internal/adapters/globmatch"
	"github.com/mental1104/immich/server/internal/adapters/postgres/sqlcgen"
	"github.com/mental1104/immich/server/internal/adapters/storage"
	"github.com/mental1104/immich/server/internal/domain"
)

var (
	timelineStage        = regexp.MustCompile(`(?i)\.immich-timeline-[a-f0-9-]+\.[a-z0-9]+$`)
	gamePrefix           = regexp.MustCompile(`^[0-9]{3,10}_$`)
	gameCapture          = regexp.MustCompile(`^[0-9]{14}_[0-9]+\.[a-zA-Z]+$`)
	errPendingCorrection = &domain.Fault{Kind: domain.Conflict, Message: "Source, destination or rule not eligible for correction"}
	errPendingRecovery   = &domain.Fault{Kind: domain.Conflict, Message: "Pending file correction requires recovery"}
)

type pendingFile struct {
	domain.PendingPlan
	Checksum, SHA256 []byte
	LockedReceipt    []byte
	Stage            string
	TransferStage    string
	Library          string
	OriginalName     string
	SnapshotPath     string
	SnapshotRecord   string
	DependentID      string
	DependentProof   string
	DependentIndex   string
	DependentSHA256  []byte
	Independent      []storage.PendingIndependentFile
	IndependentProof []string
}

func correctionTarget(raw []byte, from, action, media string) string {
	var rule struct {
		Directory struct {
			Path      string
			Recursive bool
		}
		FileName *struct {
			Operator string
			Values   []string
		}
		MediaType string
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&rule) != nil {
		return ""
	}
	if media == "VIDEO" {
		if rule.MediaType != "video" || action != "directory" {
			return ""
		}
	} else if media != "IMAGE" || (rule.MediaType != "" && rule.MediaType != "image") {
		return ""
	}
	dir := rule.Directory.Path
	if dir == "/" || !path.IsAbs(dir) || dir != path.Clean(dir) || strings.Contains(dir, "*") || !path.IsAbs(from) || path.Clean(from) != from {
		return ""
	}
	inDirectory := path.Dir(from) == dir || (rule.Directory.Recursive && strings.HasPrefix(from, dir+"/"))
	name := path.Base(from)
	match := rule.FileName == nil
	if f := rule.FileName; f != nil {
		for _, v := range f.Values {
			if v == "" {
				return ""
			}
			a, b := strings.ToLower(name), strings.ToLower(v)
			switch f.Operator {
			case "startsWith":
				match = match || strings.HasPrefix(a, b)
			case "endsWith":
				match = match || strings.HasSuffix(a, b)
			case "contains":
				match = match || strings.Contains(a, b)
			default:
				return ""
			}
		}
		if action == "prefix" && inDirectory && !match && f.Operator == "startsWith" && len(f.Values) == 1 && gamePrefix.MatchString(f.Values[0]) && gameCapture.MatchString(name) {
			return path.Join(path.Dir(from), f.Values[0]+name)
		}
	}
	if action == "directory" && !inDirectory && match {
		return path.Join(dir, name)
	}
	return ""
}

// 两次都从当前账号的既有规则推导目标。拒绝受管上传、复合资源、编辑/备份版本及共享目标。
func readPendingFile(ctx context.Context, tx pgx.Tx, user, preset string, c domain.PendingCorrection) (pendingFile, error) {
	var f pendingFile
	var raw, previous []byte
	var version, media string
	var roots, excludes []string
	err := tx.QueryRow(ctx, `SELECT a."originalPath",a."contentChecksum",l.id::text,l."importPaths",l."exclusionPatterns",p.conditions,a.checksum,a."updateId"::text,i."fileSHA256",a."originalFileName",coalesce(s.path,''),coalesce(s.signature,''),a.type::text
 FROM asset a JOIN library l ON l.id=a."libraryId" AND l."ownerId"=a."ownerId"
 JOIN fork_search_preset p ON p."userId"=a."ownerId" AND p.id=$2
 LEFT JOIN fork_iphone_source_snapshot s ON s."sourceId"=a.id AND s.checksum=a."contentChecksum"
 JOIN fork_content_index i ON i."assetId"=a.id AND i."fingerprintVersion"=1 AND i.status='ready'
 AND i.signature::jsonb->>'path'=coalesce(s.path,a."originalPath") AND i."fileSHA1"=a."contentChecksum" AND octet_length(i."fileSHA256")=32
 WHERE a."ownerId"=$1 AND a.id=$3 AND a.status='active' AND a."deletedAt" IS NULL AND l."deletedAt" IS NULL
 AND a.visibility='timeline' AND a.type IN ('IMAGE','VIDEO') AND a."isExternal" AND NOT a."isOffline" AND NOT a."isEdited" AND NOT coalesce(a.is_raw,false)
 AND a."checksumAlgorithm"='sha1-path' AND octet_length(a."contentChecksum")=20 AND a."backupMetadata" IS NULL
 AND (SELECT count(*) FROM fork_iphone_source_snapshot WHERE "sourceId"=a.id)<=1
 AND (s.path IS NOT NULL OR NOT EXISTS(SELECT FROM fork_iphone_source_snapshot WHERE "sourceId"=a.id))
 AND a."backupChecksum" IS NULL AND a."backupSourceId" IS NULL AND a."backupOriginalPath" IS NULL
 AND a."livePhotoVideoId" IS NULL
 AND NOT EXISTS(SELECT FROM asset x WHERE x."livePhotoVideoId"=a.id)
 AND NOT EXISTS(SELECT FROM asset_file WHERE "assetId"=a.id AND type='sidecar')
 AND NOT EXISTS(SELECT FROM fork_asset_version WHERE "assetId"=a.id)
 AND NOT EXISTS(SELECT FROM user_metadata WHERE "userId"=$1 AND key=$4) AND p.id::text NOT IN (`+disabledPresets+`)
 FOR UPDATE OF a,i FOR SHARE OF p,l`, user, preset, c.AssetID, sharePrefix+preset).Scan(&f.From, &f.Checksum, &f.Library, &roots, &excludes, &raw, &previous, &version, &f.SHA256, &f.OriginalName, &f.SnapshotPath, &f.SnapshotRecord, &media)
	if err != nil {
		return f, err
	}
	if f.SnapshotPath != "" {
		if !path.IsAbs(f.SnapshotPath) || path.Clean(f.SnapshotPath) != f.SnapshotPath || f.SnapshotPath == f.From || f.SnapshotRecord == "" {
			return f, errPendingCorrection
		}
		var snapshotPath, snapshotRecord string
		err = tx.QueryRow(ctx, `SELECT path,signature FROM fork_iphone_source_snapshot WHERE "sourceId"=$1 AND checksum=$2 FOR SHARE`, c.AssetID, f.Checksum).Scan(&snapshotPath, &snapshotRecord)
		if err != nil || snapshotPath != f.SnapshotPath || snapshotRecord != f.SnapshotRecord {
			return f, errPendingCorrection
		}
	}
	if f.OriginalName == "" || path.Base(f.OriginalName) != f.OriginalName || strings.HasPrefix(f.OriginalName, ".") || !strings.EqualFold(path.Ext(f.OriginalName), path.Ext(f.From)) || (c.Action != "directory" && f.OriginalName != path.Base(f.From)) {
		return f, errPendingCorrection
	}
	// 同 stem 文件只有在数据库明确登记为独立资产且原片索引可验证时才能留在原处。
	// 未登记文件、旁车和 Live Photo 仍然拒绝，不能靠扩展名推断独立性。
	names, err := storage.PendingCompanionNames(ctx, f.From)
	if err != nil {
		return f, errPendingCorrection
	}
	for _, name := range names {
		if domain.MediaType(path.Ext(name)) == "" || strings.EqualFold(name, path.Base(f.From)) {
			return f, errPendingCorrection
		}
		var peerID, peerVersion, signature string
		var sha1, sha256 []byte
		peerPath := path.Join(path.Dir(f.From), name)
		err = tx.QueryRow(ctx, `SELECT a.id::text,a."updateId"::text,i.signature,i."fileSHA1",i."fileSHA256"
 FROM asset a JOIN fork_content_index i ON i."assetId"=a.id AND i."fingerprintVersion"=1 AND i.status='ready'
 LEFT JOIN fork_iphone_source_snapshot snap ON snap."sourceId"=a.id AND snap.checksum=a."contentChecksum"
 WHERE a."originalPath"=$1 AND a."ownerId"=$2 AND a."libraryId"=$3 AND a.id<>$4
 AND a.status='active' AND a."deletedAt" IS NULL AND a."isExternal" AND NOT a."isOffline" AND NOT a."isEdited" AND NOT coalesce(a.is_raw,false)
 AND a.type IN ('IMAGE','VIDEO') AND a."backupSourceId" IS NULL AND a."backupOriginalPath" IS NULL AND a."backupChecksum" IS NULL AND a."backupMetadata" IS NULL
 AND a."livePhotoVideoId" IS NULL AND NOT EXISTS(SELECT FROM asset x WHERE x."livePhotoVideoId"=a.id)
 AND NOT EXISTS(SELECT FROM asset x WHERE x."originalPath"=a."originalPath" AND x.id<>a.id AND (x."backupSourceId" IS DISTINCT FROM a.id OR x."ownerId"<>a."ownerId" OR x."libraryId" IS DISTINCT FROM a."libraryId"))
 AND NOT EXISTS(SELECT FROM asset x WHERE x.id=$4 AND x."backupSourceId"=a.id)
 AND (SELECT count(*) FROM fork_iphone_source_snapshot WHERE "sourceId"=a.id)<=1
 AND (snap.path IS NOT NULL OR NOT EXISTS(SELECT FROM fork_iphone_source_snapshot WHERE "sourceId"=a.id))
 AND NOT EXISTS(SELECT FROM asset_file af WHERE af."assetId"=a.id AND af.type='sidecar')
 AND NOT EXISTS(SELECT FROM fork_asset_version v WHERE v."assetId"=a.id)
 AND i.signature::jsonb->>'path'=coalesce(snap.path,a."originalPath") AND i.signature::jsonb->>'updateId'=a."updateId"::text
 AND i."fileSHA1"=a."contentChecksum" AND octet_length(i."fileSHA1")=20 AND octet_length(i."fileSHA256")=32
 FOR UPDATE OF a,i`, peerPath, user, f.Library, c.AssetID).Scan(&peerID, &peerVersion, &signature, &sha1, &sha256)
		if err != nil {
			return f, errPendingCorrection
		}
		f.Independent = append(f.Independent, storage.PendingIndependentFile{Name: name, SHA1: sha1, SHA256: sha256})
		f.IndependentProof = append(f.IndependentProof, name, peerID, peerVersion, signature, hex.EncodeToString(sha1), hex.EncodeToString(sha256))
	}
	// 已改写日期的资源保留原回执校验；未改写的原片必须有 EXIF 已存在的终态任务。
	// 锁住任务行可阻止正常任务领取，避免迁移时并发启动日期写入。
	if media == "VIDEO" {
		// 原片已有日期或人工确认均无待发布写入计划；锁住终态任务并拒绝未完成回执。
		var status, reason string
		err = tx.QueryRow(ctx, `SELECT status, coalesce("errorMessage",'') FROM fork_asset_task_status
 WHERE "assetId"=$1 AND "taskName"='timeline-date-freeze' FOR UPDATE`, c.AssetID).Scan(&status, &reason)
		confirmed := status == "completed" && (reason == "TIMELINE_VIDEO_USER_CONFIRMED" || reason == "TIMELINE_VIDEO_CONFIRMED_AFTER_ERROR")
		present := status == "skipped" && reason == "TIMELINE_VIDEO_PRESENT"
		if err != nil || (!confirmed && !present) {
			return f, errPendingCorrection
		}
		var clean bool
		err = tx.QueryRow(ctx, `SELECT NOT EXISTS(SELECT FROM asset_metadata WHERE "assetId"=$1 AND key='fork.timeline-date-freeze')`, c.AssetID).Scan(&clean)
		if err != nil || !clean {
			return f, errPendingCorrection
		}
	} else {
		err = tx.QueryRow(ctx, `SELECT value#>>'{plan,stage}' FROM asset_metadata
 WHERE "assetId"=$1 AND key='fork.timeline-date-freeze' AND value->>'version'='1'
 AND value->>'phase'='embedded' AND value#>>'{plan,afterChecksum}'=encode($2::bytea,'hex') FOR UPDATE`, c.AssetID, f.Checksum).Scan(&f.Stage)
		if errors.Is(err, pgx.ErrNoRows) {
			var status, reason string
			err = tx.QueryRow(ctx, `SELECT status, coalesce("errorMessage",'')
 FROM fork_asset_task_status WHERE "assetId"=$1 AND "taskName"='timeline-date-freeze' FOR UPDATE`, c.AssetID).Scan(&status, &reason)
			if err != nil {
				return f, errPendingCorrection
			}
			if status == "skipped" && reason == "TIMELINE_EXIF_PRESENT" {
				// 行锁等待结束后用新快照确认没有任何待恢复的日期记录。
				var ok bool
				err = tx.QueryRow(ctx, `SELECT NOT EXISTS(SELECT FROM asset_metadata WHERE "assetId"=$1 AND key='fork.timeline-date-freeze')`, c.AssetID).Scan(&ok)
				if err != nil || !ok {
					return f, errPendingCorrection
				}
			} else if status == "completed" && (reason == "TIMELINE_DISPLAY_DATE/TIMELINE_EXIF_PROTECTED" || reason == "TIMELINE_DISPLAY_DATE/TIMELINE_METADATA_WARNING" || reason == "TIMELINE_DATABASE_DATE") {
				// 只接受无发布计划、无共享回执且原片摘要仍一致的日期锁。
				err = tx.QueryRow(ctx, `SELECT value FROM asset_metadata
 WHERE "assetId"=$1 AND key='fork.timeline-date-freeze' AND value->>'version'='1'
 AND value->>'phase'='locked' AND jsonb_typeof(value->'date')='object'
 AND jsonb_typeof(value->'previous')='object' AND value#>>'{previous,contentChecksum}'=encode($2::bytea,'hex')
 AND value - 'version' - 'phase' - 'date' - 'previous' = '{}'::jsonb FOR UPDATE`, c.AssetID, f.Checksum).Scan(&f.LockedReceipt)
				if err != nil {
					return f, errPendingCorrection
				}
			} else {
				return f, errPendingCorrection
			}
		} else if err != nil {
			return f, err
		} else if f.Stage == "" {
			return f, errPendingCorrection
		}
	}
	expected := sha1.Sum([]byte("path:" + f.From))
	if !bytes.Equal(expected[:], previous) || (f.Stage != "" && (path.Dir(f.Stage) != path.Dir(f.From) || !timelineStage.MatchString(f.Stage))) {
		return f, errPendingCorrection
	}
	f.To = correctionTarget(raw, f.From, c.Action, media)
	f.TransferStage = storage.PendingTransferPath(f.From, f.To)
	inside := false
	for _, root := range roots {
		root = path.Clean(root)
		if root != "/" && path.IsAbs(root) && strings.HasPrefix(f.From, root+"/") && strings.HasPrefix(f.To, root+"/") {
			inside = true
		}
	}
	if !inside {
		return f, errPendingCorrection
	}
	if len(excludes) > 0 {
		matcher, err := globmatch.NewWorkerLibraryMatcher()
		if err != nil {
			return f, err
		}
		if excluded, err := matcher.MatchWorkerLibrary(ctx, f.To, excludes, true); err != nil || excluded {
			return f, errPendingCorrection
		}
	}
	// 最多一个 iPhone 备份引用可随源路径变更；仅接受内容相同、索引指向同一快照且日期已保护的版本。
	var dependentCount int
	if err = tx.QueryRow(ctx, `SELECT count(*) FROM asset WHERE "backupSourceId"=$1`, c.AssetID).Scan(&dependentCount); err != nil || dependentCount > 1 {
		return f, errPendingCorrection
	}
	if dependentCount == 1 {
		if f.SnapshotPath == "" || f.Stage != "" || f.LockedReceipt == nil {
			return f, errPendingCorrection
		}
		err = tx.QueryRow(ctx, `SELECT c.id::text, jsonb_build_object('version',c."updateId",'checksum',encode(c.checksum,'hex'),
 'content',encode(c."contentChecksum",'hex'),'backup',encode(c."backupChecksum",'hex'),'client',encode(c."clientChecksum",'hex'),
 'backupMeta',encode(sha256(c."backupMetadata"),'hex'),'backupPath',c."backupOriginalPath",
 'name',c."originalFileName",'index',i.signature,'sha256',encode(i."fileSHA256",'hex'),'receipt',m.value,'task',t."errorMessage")::text, i.signature, i."fileSHA256"
 FROM asset c JOIN fork_content_index i ON i."assetId"=c.id AND i."fingerprintVersion"=1 AND i.status='ready'
 JOIN asset_metadata m ON m."assetId"=c.id AND m.key='fork.timeline-date-freeze'
 JOIN fork_asset_task_status t ON t."assetId"=c.id AND t."taskName"='timeline-date-freeze'
 WHERE c."backupSourceId"=$1 AND c."ownerId"=$2 AND c."libraryId"=$3 AND c."originalPath"=$4
 AND c.status='active' AND c."deletedAt" IS NULL AND c.visibility='timeline' AND c.type='IMAGE'
 AND c."isExternal" AND NOT c."isOffline" AND NOT c."isEdited" AND NOT coalesce(c.is_raw,false)
 AND c."backupChecksum" IS NOT NULL AND c."backupMetadata" IS NOT NULL AND c."contentChecksum"=$5
 AND c."livePhotoVideoId" IS NULL AND NOT EXISTS(SELECT FROM asset x WHERE x."livePhotoVideoId"=c.id OR x."backupSourceId"=c.id)
 AND NOT EXISTS(SELECT FROM asset_file af WHERE af."assetId"=c.id AND af.type='sidecar')
 AND NOT EXISTS(SELECT FROM fork_asset_version v WHERE v."assetId"=c.id)
 AND NOT EXISTS(SELECT FROM fork_iphone_image_fingerprint fp WHERE fp."assetId"=c.id)
 AND i."fileSHA1"=c."backupChecksum" AND octet_length(i."fileSHA256")=32 AND i.signature::jsonb->>'path'=$7 AND i.signature::jsonb->>'updateId'=c."updateId"::text
 AND i.signature::jsonb->>'file'=(SELECT pi.signature::jsonb->>'file' FROM fork_content_index pi WHERE pi."assetId"=$1 AND pi."fingerprintVersion"=1 AND pi."fileSHA256"=$6)
 AND t.status='completed' AND t."errorMessage" IN ('TIMELINE_DISPLAY_DATE/TIMELINE_EXIF_PROTECTED','TIMELINE_DISPLAY_DATE/TIMELINE_METADATA_WARNING','TIMELINE_DATABASE_DATE')
 AND m.value->>'version'='1' AND m.value->>'phase'='locked' AND jsonb_typeof(m.value->'date')='object'
 AND jsonb_typeof(m.value->'previous')='object' AND m.value#>>'{previous,contentChecksum}'=encode($5::bytea,'hex')
 AND m.value-'version'-'phase'-'date'-'previous'='{}'::jsonb
 FOR UPDATE OF c,i,m,t`, c.AssetID, user, f.Library, f.From, f.Checksum, f.SHA256, f.SnapshotPath).Scan(&f.DependentID, &f.DependentProof, &f.DependentIndex, &f.DependentSHA256)
		if err != nil {
			return f, errPendingCorrection
		}
	}
	// 已有目录直接使用；新目录必须位于同一库已收录的非根目录下，真实目录和链接仍由文件层逐级校验。
	parent := path.Dir(path.Dir(f.To))
	allowEmpty := false
	for _, root := range roots {
		root = path.Clean(root)
		if parent != root && strings.HasPrefix(parent, root+"/") {
			allowEmpty = true
		}
	}
	var safe bool
	err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT FROM asset WHERE "libraryId"=$1 AND "ownerId"=$2 AND "deletedAt" IS NULL
 AND "isExternal" AND NOT "isOffline" AND id<>$3 AND ("originalPath"=$4||'/'||"originalFileName" OR ($8::boolean AND starts_with("originalPath",$9||'/'))))
 AND NOT EXISTS(SELECT FROM asset WHERE (id<>$3 AND "originalPath"=$5 AND id::text<>$7) OR "originalPath"=$6 OR "backupOriginalPath" IN ($5,$6))`, f.Library, user, c.AssetID, path.Dir(f.To), f.From, f.To, f.DependentID, allowEmpty, parent).Scan(&safe)
	if err != nil || !safe {
		return f, errPendingCorrection
	}
	proofParts := []string{user, c.AssetID, preset, c.Action, media, f.Library, f.From, f.To, f.OriginalName, version, string(previous), string(raw), string(f.Checksum), string(f.SHA256), f.Stage, f.SnapshotPath, f.SnapshotRecord, f.DependentID, f.DependentProof}
	proofParts = append(proofParts, f.IndependentProof...)
	if f.LockedReceipt != nil {
		proofParts = append(proofParts, string(f.LockedReceipt))
	}
	digest := sha256.Sum256([]byte(strings.Join(proofParts, "\x00")))
	f.Proof = hex.EncodeToString(digest[:])
	return f, nil
}

// 对变更后的真实行复用服务端相簿匹配器，禁止误入其他自动共享规则。
func (s *MediaStore) checkCorrectionRules(ctx context.Context, tx pgx.Tx, user, preset, id string) error {
	rows, err := tx.Query(ctx, `SELECT p.id::text,p.conditions FROM fork_search_preset p WHERE p."userId"=$1 AND (p.id=$2 OR EXISTS(
 SELECT FROM user_metadata m WHERE m."userId"=p."userId" AND m.key='fork-smart-share:'||p.id::text))`, user, preset)
	if err != nil {
		return err
	}
	rules, err := pgx.CollectRows(rows, pgx.RowToStructByPos[struct {
		ID  string
		Raw []byte
	}])
	if err != nil || len(rules) == 0 || s.smartFilter == nil {
		return errPendingCorrection
	}
	for _, r := range rules {
		q, err := s.smartFilter(r.Raw)
		if err != nil {
			return err
		}
		b := searchSQL{args: []any{id}}
		expr, err := b.structuredBranch(q.Filter)
		if err != nil {
			return err
		}
		var branches []string
		for _, branch := range q.Or {
			part, e := b.structuredBranch(branch)
			if e != nil {
				return e
			}
			branches = append(branches, part)
		}
		if len(branches) > 0 {
			expr += " AND (" + strings.Join(branches, " OR ") + ")"
		}
		var matches bool
		err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT FROM asset LEFT JOIN asset_exif ON asset_exif."assetId"=asset.id WHERE asset.id=$1 AND `+expr+")", b.args...).Scan(&matches)
		if err != nil || matches != (r.ID == preset) {
			return errPendingCorrection
		}
	}
	return nil
}

// 预览不写库。确认先持久化复原资料，锁内重新核对、更新路径身份并在最后执行不覆盖移动。
// 若 COMMIT 回执丢失，绝不猜测提交状态反向移动。未完成记录保留给运维核对。
func (s *MediaStore) CorrectPending(ctx context.Context, user, preset string, c domain.PendingCorrection) (domain.PendingPlan, error) {
	var f pendingFile
	var empty domain.PendingPlan
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var err error
		f, err = readPendingFile(ctx, tx, user, preset, c)
		return err
	})
	digests := storage.PendingDigests{SHA1: f.Checksum, SHA256: f.SHA256}
	if err != nil || !pendingSnapshotMatches(ctx, f) || storage.CheckPendingFileIndependent(ctx, f.From, f.To, digests, f.Independent) != nil {
		return empty, errPendingCorrection
	}
	if c.Confirm == "" {
		return f.PendingPlan, nil
	}
	if c.Confirm != f.Proof || ctx.Err() != nil {
		return empty, errPendingCorrection
	}
	key := "fork-pending-correction:" + c.AssetID
	journal, _ := json.Marshal(f)
	tag, err := s.pool.Exec(ctx, `INSERT INTO user_metadata("userId",key,value) VALUES($1,$2,$3::jsonb) ON CONFLICT DO NOTHING`, user, key, journal)
	if err != nil || tag.RowsAffected() != 1 {
		return empty, errPendingRecovery
	}
	// 用户已确认且恢复记录已持久化，避免客户端退出中断文件发布后的数据库提交。
	ctx, finish := context.WithTimeout(context.WithoutCancel(ctx), 20*time.Second)
	defer finish()
	moved := false
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SET LOCAL lock_timeout='2s'; SELECT pg_advisory_xact_lock(851)`); err != nil {
			return err
		}
		if _, err := sqlcgen.New(tx).LockSearchPresetOwner(ctx, user); err != nil {
			return err
		}
		fresh, err := readPendingFile(ctx, tx, user, preset, c)
		if err != nil || fresh.Proof != f.Proof || !pendingSnapshotMatches(ctx, fresh) {
			return errPendingCorrection
		}
		sum := sha1.Sum([]byte("path:" + f.To))
		name := f.OriginalName
		if c.Action == "prefix" {
			name = path.Base(f.To)
		}
		tag, err := tx.Exec(ctx, `UPDATE asset SET "originalPath"=$2,"originalFileName"=$3,checksum=$4 WHERE id=$1 AND "originalPath"=$5 AND "originalFileName"=$6`, c.AssetID, f.To, name, sum[:], f.From, f.OriginalName)
		if err != nil || tag.RowsAffected() != 1 {
			return errPendingCorrection
		}
		if err = s.checkCorrectionRules(ctx, tx, user, preset, c.AssetID); err != nil {
			return err
		}
		tag, err = tx.Exec(ctx, `DELETE FROM user_metadata WHERE "userId"=$1 AND key=$2 AND value=$3::jsonb`, user, key, journal)
		if err != nil || tag.RowsAffected() != 1 {
			return errPendingCorrection
		}
		// 先让原有延迟触发器递增代数、使旧证据失效。移动后只恢复复核过的这一行。
		if _, err = tx.Exec(ctx, "SET CONSTRAINTS fork_content_inventory_generation IMMEDIATE"); err != nil {
			return err
		}
		if err = storage.MovePendingFileIndependent(ctx, f.From, f.To, digests, fresh.Independent); err != nil {
			if errors.Is(err, storage.ErrPendingPublished) {
				moved = true
			}
			return err
		}
		moved = true
		if err = refreshPendingEvidence(ctx, tx, c.AssetID, f); err != nil {
			return err
		}
		if f.DependentID != "" {
			var linked bool
			if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT FROM asset WHERE id=$1 AND "backupSourceId"=$2 AND "originalPath"=$3 AND "contentChecksum"=$4)`, f.DependentID, c.AssetID, f.To, f.Checksum).Scan(&linked); err != nil || !linked {
				return errPendingRecovery
			}
			// 备份版本可能由快照和备份元数据重建，摘要与外部原片不同；原快照与元数据不变时只刷新版本戳。
			tag, e := tx.Exec(ctx, `UPDATE fork_content_index i SET status='ready',
 signature=jsonb_set(jsonb_set(i.signature::jsonb,'{updateId}',to_jsonb(a."updateId"::text)),'{file}',to_jsonb(source.signature::jsonb->>'file'))::text,"checkedAt"=now()
 FROM asset a JOIN fork_content_index source ON source."assetId"=$2 AND source."fingerprintVersion"=1 AND source.status='ready' WHERE a.id=$1 AND a."backupSourceId"=$2 AND a."originalPath"=$3
 AND i."assetId"=a.id AND i."fingerprintVersion"=1 AND i.status='changed'
 AND i.signature=$4 AND i."fileSHA1"=a."backupChecksum" AND i."fileSHA256"=$5`,
				f.DependentID, c.AssetID, f.To, f.DependentIndex, f.DependentSHA256)
			if e != nil || tag.RowsAffected() != 1 {
				return errPendingRecovery
			}
		}
		return nil
	})
	if err != nil {
		if moved {
			return empty, errPendingRecovery
		}
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
		defer cancel()
		if _, e := s.pool.Exec(cleanup, `DELETE FROM user_metadata WHERE "userId"=$1 AND key=$2 AND value=$3::jsonb`, user, key, journal); e != nil {
			return empty, errPendingRecovery
		}
		return empty, errPendingCorrection
	}
	f.Applied = true
	return f.PendingPlan, nil
}

// 快照保持原位；其内容必须与即将移动的外部文件逐字节一致。
func pendingSnapshotMatches(ctx context.Context, f pendingFile) bool {
	if f.SnapshotPath == "" {
		return true
	}
	evidence, _, err := (&storage.ContentFiles{}).Inspect(ctx, f.SnapshotPath)
	return err == nil && bytes.Equal(evidence.FileSHA1, f.Checksum) && bytes.Equal(evidence.FileSHA256, f.SHA256)
}

// 文件改名会改变 ctime。用相同原片的双摘要更新索引和已完成的日期写入回执，
// 让上传判重与目录监听仍能验证同一文件。保留写入前证据及备份，绝不改动未发布的计划。
func refreshPendingEvidence(ctx context.Context, tx pgx.Tx, id string, f pendingFile) error {
	evidence, signature, err := (&storage.ContentFiles{}).Inspect(ctx, f.To)
	if err != nil || !bytes.Equal(evidence.FileSHA1, f.Checksum) || !bytes.Equal(evidence.FileSHA256, f.SHA256) {
		return errPendingRecovery
	}
	indexPath, indexSignature := f.To, signature
	if f.SnapshotPath != "" {
		snapshot, sig, e := (&storage.ContentFiles{}).Inspect(ctx, f.SnapshotPath)
		if e != nil || !bytes.Equal(snapshot.FileSHA1, f.Checksum) || !bytes.Equal(snapshot.FileSHA256, f.SHA256) {
			return errPendingRecovery
		}
		indexPath, indexSignature = f.SnapshotPath, sig
	}
	oldIndexPath := f.From
	if f.SnapshotPath != "" {
		oldIndexPath = f.SnapshotPath
	}
	tag, err := tx.Exec(ctx, `UPDATE fork_content_index i SET status='ready',
 signature=(i.signature::jsonb || jsonb_build_object('path',$7::text,'file',$3::text,'updateId',a."updateId"::text))::text,"checkedAt"=now()
 FROM asset a WHERE a.id=$1 AND i."assetId"=a.id AND i."fingerprintVersion"=1 AND i.status='changed'
 AND i.signature::jsonb->>'path'=$4 AND i."fileSHA1"=$5 AND i."fileSHA256"=$6 AND a."originalPath"=$2`, id, f.To, indexSignature, oldIndexPath, f.Checksum, f.SHA256, indexPath)
	if err != nil || tag.RowsAffected() != 1 {
		return errPendingRecovery
	}
	if f.Stage != "" {
		stage := path.Join(path.Dir(f.To), path.Base(f.Stage))
		tag, err = tx.Exec(ctx, `UPDATE asset_metadata SET value=jsonb_set(jsonb_set(value,'{publishedSignature}',to_jsonb($2::text)),'{plan,stage}',to_jsonb($3::text))
 WHERE "assetId"=$1 AND key='fork.timeline-date-freeze' AND value->>'phase'='embedded' AND value#>>'{plan,stage}'=$4`, id, signature, stage, f.Stage)
		if err != nil || tag.RowsAffected() != 1 {
			return errPendingRecovery
		}
	}
	_, err = tx.Exec(ctx, `UPDATE fork_iphone_image_fingerprint SET signature=$2 WHERE "assetId"=$1 AND "fileChecksum"=$3`, id, indexSignature, f.Checksum)
	return err
}
