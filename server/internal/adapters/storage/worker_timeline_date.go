package storage

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha1"
	"crypto/sha256"
	_ "embed"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/mental1104/immich/server/internal/config"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/history"
	"github.com/mental1104/immich/server/internal/ports"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// WorkerTimelineFiles 借用既有恢复读取器与固定 ExifTool，原片写入仅限数据库验证后的同目录原子发布。
type WorkerTimelineFiles struct {
	*MediaFiles
	binary               string
	dateArgs, backupArgs []string
}

// NewWorkerTimelineFiles 绑定真实文件适配与绝对工具路径，不创建目录或运行命令。
func NewWorkerTimelineFiles(media *MediaFiles, binary string) (*WorkerTimelineFiles, error) {
	if media == nil || !filepath.IsAbs(binary) {
		return nil, errors.New("timeline files require media and absolute ExifTool")
	}
	var source struct{ Date, Backup []string }
	if err := json.Unmarshal(workerTimelineExifArguments, &source); err != nil {
		return nil, err
	}
	return &WorkerTimelineFiles{MediaFiles: media, binary: binary, dateArgs: source.Date, backupArgs: source.Backup}, nil
}

// timelineTool 在 ctx 和原两分钟期限下执行固定 ExifTool 参数，不经 shell 或吞掉退出错误。
func (s *WorkerTimelineFiles) timelineTool(ctx context.Context, args ...string) ([]byte, error) {
	child, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	command := exec.CommandContext(child, s.binary, args...)
	output, err := command.Output()
	if child.Err() != nil {
		return nil, child.Err()
	}
	return output, err
}

// timelineRead 严格读取原分组标签，backup=true时计算图像SHA256；非零退出不能变为空标签。
func (s *WorkerTimelineFiles) timelineRead(ctx context.Context, path string, backup bool) (map[string]any, error) {
	if strings.ContainsAny(path, "\r\n\x00") {
		return nil, errors.New("invalid timeline source path")
	}
	args := append([]string{}, s.dateArgs...)
	if backup {
		args = append([]string{}, s.backupArgs...)
	}
	absolute, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	for i, value := range args {
		if value == "/__UNIMICH_TIMELINE_SOURCE__" {
			args[i] = absolute
		}
	}
	child, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	command := exec.CommandContext(child, s.binary, args...)
	output, stderr := &bytes.Buffer{}, &bytes.Buffer{}
	command.Stdout = output
	command.Stderr = stderr
	// 只分发普通日期读取，备份证据和最终读回始终在 NAS 获取。
	var commandErr error
	var remote []byte
	if !backup && history.ImagePath(path) {
		remote = history.Try(child, history.ID(ctx), history.ReadDate, func() ([]byte, error) { return history.Image(path, nil) }, 1<<20)
	}
	if len(remote) > 0 {
		output.Write(remote)
	} else {
		commandErr = command.Run()
	}
	if child.Err() != nil {
		return nil, child.Err()
	}
	var rows []map[string]any
	if err = json.Unmarshal(output.Bytes(), &rows); err != nil || len(rows) != 1 {
		if commandErr != nil {
			return nil, commandErr
		}
		return nil, errors.New("invalid timeline metadata response")
	}
	tags := rows[0]
	if len(remote) > 0 {
		tags["SourceFile"] = absolute
	}
	invalid := map[string]any{}
	for key, value := range tags {
		fixed, raw := timelineUnwrapRaw(value)
		tags[key] = fixed
		if raw != nil {
			invalid[key] = raw
		}
	}
	if len(invalid) > 0 {
		tags["invalidUtf8Bytes"] = invalid
	}
	errorsList, warnings := []any{}, []any{}
	for _, key := range []string{"Error", "ExifTool:Error"} {
		if text, ok := tags[key].(string); ok && strings.TrimSpace(text) != "" {
			errorsList = append(errorsList, text)
		}
	}
	for _, key := range []string{"Warning", "ExifTool:Warning"} {
		if text, ok := tags[key].(string); ok && strings.TrimSpace(text) != "" {
			warnings = append(warnings, text)
		}
	}
	for _, line := range strings.Split(stderr.String(), "\n") {
		if strings.HasPrefix(line, "Warning:") {
			warnings = append(warnings, line)
		} else if strings.HasPrefix(line, "Error:") {
			errorsList = append(errorsList, line)
		}
	}
	// JSON 会折叠重复警告，必须再读取所有同名标签。未知厂商块只允许原样保留。
	if commandErr == nil && len(errorsList) == 0 && len(warnings) == 1 {
		warning, _ := warnings[0].(string)
		jpeg := tags["File:FileType"] == "JPEG"
		if (warning == timelineMicrosoftWarning && (jpeg || tags["File:FileType"] == "PNG")) || (jpeg && warning == timelineMakerWarning) {
			probe := exec.CommandContext(child, s.binary, "-a", "-s", "-s", "-Warning", "-Error", "--", absolute)
			if out, e := probe.CombinedOutput(); e == nil && strings.TrimSpace(string(out)) == "Warning: "+warning {
				if warning == timelineMicrosoftWarning {
					warnings = nil
				} else if raw, e := s.timelineTool(child, "-b", "-MakerNotes", "--", absolute); e == nil && len(raw) > 0 {
					// 保留在内部标签中，timelineMetadataPreserved 会比较写前和写后的完整原始字节。
					tags["rawMakerNotes"] = raw
					warnings = nil
				}
			}
		}
	}
	tags["errors"], tags["warnings"] = errorsList, warnings
	if !backup && commandErr == nil && stderr.Len() == 0 && len(errorsList) == 0 && (len(warnings) > 0 || tags["ExifTool:Warning"] != nil) {
		if date, ok := tags["EXIF:ExifIFD:DateTimeOriginal"].(string); ok && domain.ValidOriginalDate(date) {
			tags["dateNotices"] = s.dateNotices(child, absolute, date)
		}
	}
	return tags, nil
}

const timelineMicrosoftWarning = history.MicrosoftWarning
const timelineMakerWarning = "[minor] Unrecognized MakerNotes"

var timelineSidecarWarning = regexp.MustCompile(`(?:^|:)(?:Error|Warning)$`)

// ReadWorkerTimelineTags 现有旁车仅确切 ENOENT 可回退；错误、目录和非空警告均拒绝，原片严格读取。
func (s *WorkerTimelineFiles) ReadWorkerTimelineTags(ctx context.Context, path string, sidecar bool) (map[string]any, error) {
	if !sidecar {
		return s.timelineRead(ctx, path, false)
	}
	info, err := os.Stat(path)
	var tags map[string]any
	if err == nil {
		if !info.Mode().IsRegular() {
			err = errors.New("INVALID_TIMELINE_SIDECAR")
		} else {
			tags, err = s.timelineRead(ctx, path, false)
		}
	}
	if err != nil {
		_, statusErr := os.Stat(path)
		if errors.Is(statusErr, os.ErrNotExist) {
			return nil, nil
		}
		return nil, errors.New("TIMELINE_SIDECAR_READ_FAILED")
	}
	for key, value := range tags {
		if key != "errors" && key != "warnings" && !timelineSidecarWarning.MatchString(key) {
			continue
		}
		switch v := value.(type) {
		case string:
			if v != "" {
				return nil, errors.New("TIMELINE_SIDECAR_METADATA_WARNING")
			}
		case []any:
			if len(v) > 0 {
				return nil, errors.New("TIMELINE_SIDECAR_METADATA_WARNING")
			}
		}
	}
	return tags, nil
}

// WorkerTimelineSignature 保留原 dev:ino:size:mtimeNs:ctimeNs 并拒绝链接或非规范路径；ctx取消立即停止。
func (s *WorkerTimelineFiles) WorkerTimelineSignature(ctx context.Context, path string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	info, err := os.Lstat(path)
	if err != nil {
		return "", err
	}
	actual, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() || actual != path {
		return "", errors.New("UNSAFE_TIMELINE_FILE")
	}
	return backupSignature(info)
}

// WorkerTimelineChecksum 仅对最大64MiB普通文件读取SHA1，和原源一致不以路径身份checksum代替内容摘要。
func (s *WorkerTimelineFiles) WorkerTimelineChecksum(ctx context.Context, path string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	info, err := os.Lstat(path)
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() || info.Size() > 64*1024*1024 {
		return "", errors.New("UNSAFE_TIMELINE_FILE")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	sum := sha1.Sum(data)
	return hex.EncodeToString(sum[:]), ctx.Err()
}

// timelineFingerprint 比较原编码扫描/颜色解释及PNG非元数据块，禁止只比较可重新压缩的像素。
func timelineFingerprint(data []byte) (string, error) {
	if bytes.HasPrefix(data, []byte{137, 80, 78, 71, 13, 10, 26, 10}) {
		if len(data) < 8 {
			return "", errors.New("Invalid PNG")
		}
		core := sha256.New()
		core.Write(data[:8])
		for at := 8; at < len(data); {
			if at+12 > len(data) {
				return "", errors.New("Invalid PNG chunk")
			}
			size := int(binary.BigEndian.Uint32(data[at:]))
			end := at + 12 + size
			if end > len(data) {
				return "", errors.New("Invalid PNG chunk")
			}
			kind := string(data[at+4 : at+8])
			if kind != "eXIf" && kind != "tEXt" && kind != "zTXt" && kind != "iTXt" {
				core.Write(data[at:end])
			}
			at = end
			if kind == "IEND" {
				core.Write(data[at:])
				return hex.EncodeToString(core.Sum(nil)), nil
			}
		}
		return "", errors.New("Missing PNG end")
	}
	if len(data) < 4 || binary.BigEndian.Uint16(data) != 0xffd8 {
		return "", errors.New("Unsupported backup reference image")
	}
	core, rendering := sha256.New(), sha256.New()
	core.Write(data[:2])
	for at := 2; at < len(data); {
		start := at
		if data[at] != 255 {
			return "", errors.New("Invalid JPEG marker")
		}
		at++
		for at < len(data) && data[at] == 255 {
			at++
		}
		if at >= len(data) {
			return "", errors.New("Truncated JPEG marker")
		}
		marker := data[at]
		at++
		if marker == 0xda || marker == 0xd9 {
			core.Write(data[start:])
			return hex.EncodeToString(core.Sum(nil)) + ":" + hex.EncodeToString(rendering.Sum(nil)), nil
		}
		if at+2 > len(data) {
			return "", errors.New("Truncated JPEG marker")
		}
		size := int(binary.BigEndian.Uint16(data[at:]))
		end := at + size
		if size < 2 || end > len(data) {
			return "", errors.New("Invalid JPEG segment length")
		}
		payload := data[at+2 : end]
		if marker >= 0xe0 && marker <= 0xef || marker == 0xfe {
			if bytes.HasPrefix(payload, []byte("ICC_PROFILE")) || marker == 0xee {
				rendering.Write(data[start:end])
			}
		} else {
			core.Write(data[start:end])
		}
		at = end
	}
	return "", errors.New("Missing JPEG scan")
}

// timelineImageEvidence 在分组标签读取前后验证源签名，并返回原像素哈希+编码哈希、完整checksum和大小。
func (s *WorkerTimelineFiles) timelineImageEvidence(ctx context.Context, path string) (checksum, image, signature string, size int64, tags map[string]any, err error) {
	signature, err = s.WorkerTimelineSignature(ctx, path)
	if err != nil {
		return
	}
	info, err := os.Lstat(path)
	if err != nil {
		return
	}
	if info.Size() > 64*1024*1024 {
		err = errors.New("Unsafe backup reference file")
		return
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return
	}
	tags, err = s.timelineRead(ctx, path, true)
	if err != nil {
		return
	}
	for _, key := range []string{"errors", "warnings"} {
		if values, ok := tags[key].([]any); ok && len(values) > 0 {
			err = errors.New("Backup reference metadata has warnings")
			return
		}
	}
	pixel, ok := tags["File:ImageDataHash"].(string)
	if !ok || !regexp.MustCompile(`(?i)^[a-f0-9]{64}$`).MatchString(pixel) {
		err = errors.New("Missing backup image checksum")
		return
	}
	after, err := s.WorkerTimelineSignature(ctx, path)
	if err != nil {
		return
	}
	if signature != after {
		err = errors.New("Backup reference file changed during reading")
		return
	}
	encoding, err := timelineFingerprint(data)
	if err != nil {
		return
	}
	sum := sha1.Sum(data)
	return hex.EncodeToString(sum[:]), pixel + ":" + encoding, signature, int64(len(data)), tags, nil
}

// timelineMetadataPreserved 逐字段保持原业务标签；只放行原源码列出的日期、指针和工具结构例外。
func timelineMetadataPreserved(before, after map[string]any, thumbnail bool) bool {
	for key, value := range before {
		if regexp.MustCompile(`^(File|System|Composite|ExifTool)(:|$)`).MatchString(key) || key == "SourceFile" || key == "errors" || key == "warnings" || strings.HasSuffix(key, "DateTimeOriginal") || strings.HasSuffix(key, "OffsetTimeOriginal") || key == "XMP:XMP-x:XMPToolkit" || regexp.MustCompile(`^MPF:.*:MPImageStart$`).MatchString(key) {
			continue
		}
		if key == "EXIF:IFD1:ThumbnailOffset" {
			if !thumbnail {
				return false
			}
			continue
		}
		if key == "EXIF:ExifIFD:OtherImageStart" && before["EXIF:ExifIFD:OtherImageLength"] == float64(0) && after["EXIF:ExifIFD:OtherImageLength"] == float64(0) {
			continue
		}
		if key == "XMP:XMP-dc:Identifier" {
			old, ok := value.([]any)
			if !ok {
				old = []any{value}
			}
			next, ok := after[key].([]any)
			if !ok {
				next = []any{after[key]}
			}
			for _, item := range old {
				found := false
				for _, v := range next {
					found = found || reflect.DeepEqual(item, v)
				}
				if !found {
					return false
				}
			}
			continue
		}
		if !reflect.DeepEqual(value, after[key]) {
			return false
		}
	}
	return true
}

// timelineCopyExclusive 沿原COPYFILE_EXCL创建副本，复制内容与模式；失败保留原copyFile的部分目标边界。
func timelineCopyExclusive(ctx context.Context, old, next string) error {
	source, err := os.Open(old)
	if err != nil {
		return err
	}
	defer source.Close()
	info, err := source.Stat()
	if err != nil {
		return err
	}
	target, err := os.OpenFile(next, os.O_CREATE|os.O_EXCL|os.O_WRONLY, info.Mode().Perm())
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(target, backupCopyContext{ctx, source})
	closeErr := target.Close()
	if copyErr != nil {
		return copyErr
	}
	return closeErr
}

// timelineSync 同步已创建文件的内容后关闭；同步或关闭失败均传播，不视作已发布。
func timelineSync(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	err = f.Sync()
	closeErr := f.Close()
	if err != nil {
		return err
	}
	return closeErr
}

// PrepareWorkerTimelineFile 在同目录隔离副本写日期，并验证备份、图像、旧标签、日期读回和原文件未变。
func (s *WorkerTimelineFiles) PrepareWorkerTimelineFile(ctx context.Context, path, id string, date ports.WorkerTimelineDate, backupRoot string) (plan ports.WorkerTimelinePlan, err error) {
	info, err := os.Lstat(path)
	if err != nil {
		return
	}
	actual, err := filepath.EvalSymlinks(path)
	if err != nil {
		return
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || !info.Mode().IsRegular() || stat.Nlink != 1 || info.Size() > 64*1024*1024 || actual != path {
		return plan, errors.New("UNSAFE_TIMELINE_FILE")
	}
	before, image, signature, _, tags, err := s.timelineImageEvidence(ctx, path)
	if err != nil {
		return
	}
	if tags["File:FileType"] != "JPEG" && tags["File:FileType"] != "PNG" {
		return plan, errors.New("UNSUPPORTED_TIMELINE_FORMAT")
	}
	root, err := filepath.Abs(backupRoot)
	if err != nil {
		return
	}
	if root == filepath.Dir(path) || strings.HasPrefix(path, root+"/") {
		return plan, errors.New("UNSAFE_TIMELINE_BACKUP_ROOT")
	}
	random := make([]byte, 16)
	if _, err = rand.Read(random); err != nil {
		return
	}
	random[6] = (random[6] & 15) | 64
	random[8] = (random[8] & 63) | 128
	uuid := fmt.Sprintf("%x-%x-%x-%x-%x", random[:4], random[4:6], random[6:8], random[8:10], random[10:])
	// 部分导出程序用错扩展名。只修正临时副本，原件路径与备份沿用原后缀。
	ext := timelineStageExtension(filepath.Ext(path), tags["File:FileType"])
	stage := filepath.Join(filepath.Dir(path), ".immich-timeline-"+uuid+ext)
	backup := filepath.Join(root, id, before+filepath.Ext(path))
	defer func() {
		if err != nil {
			if removeErr := os.Remove(stage); removeErr != nil && !errors.Is(removeErr, os.ErrNotExist) {
				err = removeErr
			}
		}
	}()
	if err = timelineCopyExclusive(ctx, path, stage); err != nil {
		return
	}
	if err = os.MkdirAll(filepath.Dir(backup), 0700); err != nil {
		return
	}
	if err = timelineCopyExclusive(ctx, path, backup); err != nil && !errors.Is(err, os.ErrExist) {
		return
	}
	checksum, err := s.WorkerTimelineChecksum(ctx, backup)
	if err != nil {
		return
	}
	if checksum != before {
		return plan, errors.New("TIMELINE_BACKUP_MISMATCH")
	}
	if err = os.Chmod(backup, 0600); err != nil {
		return
	}
	if err = timelineSync(backup); err != nil {
		return
	}
	instant, err := time.Parse(time.RFC3339Nano, fmt.Sprint(date["instant"]))
	if err != nil {
		return
	}
	location, err := config.BackupTimeLocation(fmt.Sprint(date["timeZone"]))
	if err != nil {
		return
	}
	local := instant.In(location)
	rawDate := local.Format("2006:01:02 15:04:05")
	offset := local.Format("-07:00")
	identifiers := []string{}
	if old := tags["XMP:XMP-dc:Identifier"]; old != nil {
		switch values := old.(type) {
		case []any:
			for _, v := range values {
				identifiers = append(identifiers, fmt.Sprint(v))
			}
		default:
			identifiers = append(identifiers, fmt.Sprint(old))
		}
	}
	encoded, err := json.Marshal(date)
	if err != nil {
		return
	}
	identifier := "urn:immich:timeline-date:v1:" + timelineBase64(encoded)
	identifiers = append(identifiers, identifier)
	// 保留原WriteTask的unit separator、HTML编码和struct模式；Identifier是标量时不能偷偷改成列表追加语义。
	args := []string{"-sep", "\x1f", "-E", "-api", "struct=2", "-EXIF:DateTimeOriginal=" + rawDate, "-EXIF:OffsetTimeOriginal=" + offset}
	_, hasXMP := tags["XMP:XMP-exif:DateTimeOriginal"]
	preserveXMP := hasXMP && date["source"] != "manual"
	if !preserveXMP {
		args = append(args, "-XMP-exif:DateTimeOriginal="+rawDate+offset)
	}
	encodedIdentifiers := make([]string, len(identifiers))
	for i, value := range identifiers {
		encodedIdentifiers[i] = timelineWriteText(value)
	}
	args = append(args, "-XMP-dc:Identifier="+strings.Join(encodedIdentifiers, "\x1f"), "-overwrite_original")
	args = append(args, "--", stage)
	// Mac 只修改临时副本。NAS 按原流程逐项检查画面、标签、读回日期、原文件签名和备份。
	updated := history.Try(ctx, history.ID(ctx), history.WriteDate, func() ([]byte, error) {
		if !history.ImagePath(stage) {
			return nil, errors.New("unsupported history file")
		}
		values := []string{rawDate, offset, strings.Join(encodedIdentifiers, "\x1f")}
		if tags["ExifTool:Warning"] == timelineMicrosoftWarning {
			values = append(values, history.MicrosoftWarning)
		}
		if preserveXMP {
			values = append(values, history.PreserveXMP)
		}
		return history.Image(stage, values)
	}, history.MaxFile)
	if len(updated) > 0 {
		if err = replaceHistoryStage(stage, updated); err != nil {
			return
		}
	} else {
		_, err = s.timelineTool(ctx, args...)
	}
	if err != nil && tags["File:FileType"] == "PNG" && tags["ExifTool:Warning"] == timelineMicrosoftWarning {
		// 部分带 MicrosoftPhoto 标签的 PNG 在写入时才暴露 IFD0 自引用。只允许在未改变的临时副本重试。
		var failure *exec.ExitError
		if errors.As(err, &failure) && timelineIFDWarning(string(failure.Stderr), stage, false) {
			if sum, check := s.WorkerTimelineChecksum(ctx, stage); check == nil && sum == before {
				child, cancel := context.WithTimeout(ctx, 2*time.Minute)
				defer cancel()
				command := exec.CommandContext(child, s.binary, append([]string{"-m"}, args...)...)
				var stderr bytes.Buffer
				command.Stderr = &stderr
				if command.Run() == nil && timelineIFDWarning(stderr.String(), stage, true) {
					err = nil
				}
			}
		}
	}
	if err != nil {
		return
	}
	after, afterImage, _, afterSize, written, err := s.timelineImageEvidence(ctx, stage)
	if err != nil {
		return
	}
	thumbnail := false
	if _, exists := tags["EXIF:IFD1:ThumbnailOffset"]; exists {
		a, e := s.timelineTool(ctx, "-b", "-ThumbnailImage", "--", path)
		if e != nil {
			return plan, e
		}
		b, e := s.timelineTool(ctx, "-b", "-ThumbnailImage", "--", stage)
		if e != nil {
			return plan, e
		}
		thumbnail = len(a) > 0 && bytes.Equal(a, b)
		if !thumbnail {
			return plan, errors.New("TIMELINE_CONTENT_CHANGED")
		}
	}
	if image != afterImage || !timelineMetadataPreserved(tags, written, thumbnail) {
		return plan, errors.New("TIMELINE_CONTENT_CHANGED")
	}
	if written["EXIF:ExifIFD:DateTimeOriginal"] != rawDate || written["EXIF:ExifIFD:OffsetTimeOriginal"] != offset {
		return plan, errors.New("TIMELINE_DATE_READBACK_MISMATCH")
	}
	current, err := s.WorkerTimelineSignature(ctx, path)
	if err != nil {
		return
	}
	if current != signature {
		return plan, errors.New("TIMELINE_FILE_CHANGED")
	}
	if err = exec.CommandContext(ctx, "cp", "--attributes-only", "--preserve=all", "--", path, stage).Run(); err != nil {
		return
	}
	if err = timelineSync(stage); err != nil {
		return
	}
	return ports.WorkerTimelinePlan{Stage: stage, Backup: backup, BeforeChecksum: before, AfterChecksum: after, Signature: signature, Image: image, AfterSize: afterSize}, nil
}

// timelineBase64 保留原标准base64url无填充标记，不使用文件路径作标识。
func timelineBase64(value []byte) string { return base64.RawURLEncoding.EncodeToString(value) }

// PublishWorkerTimelineFile 仅在应用事务回调中原子rename，再同步父目录；失败仍保留prepared证据以供重入。
func (s *WorkerTimelineFiles) PublishWorkerTimelineFile(ctx context.Context, stage, path string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := os.Rename(stage, path); err != nil {
		return err
	}
	return timelineSync(filepath.Dir(path))
}

// RemoveWorkerTimelineStage 仅清本轮已验证stage，沿原force:true忽略缺失，不删除恢复备份或原片。
func (s *WorkerTimelineFiles) RemoveWorkerTimelineStage(ctx context.Context, path string) error {
	err := os.Remove(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

// workerTimelineExifArguments 是固定39.0.1 ReadRawTask.for生成的纯CLI参数，含原无效UTF-8保护；版本/来源随JSON保留。
//
//go:embed worker_timeline_date_exif_args.json
var workerTimelineExifArguments []byte

// timelineWriteText 复现WriteTask的ASCII兼容HTML数字实体与空白编码，保留allowUnsafeSymbols下的原ASCII符号。
func timelineWriteText(value string) string {
	var out strings.Builder
	for _, c := range value {
		if c > 126 || c < 32 && c != ' ' || c == 127 {
			fmt.Fprintf(&out, "&#%d;", c)
		} else {
			out.WriteRune(c)
		}
	}
	return out.String()
}

// timelineUnwrapRaw 仅解开原ReadRawTask UTF-8信封；不套用ReadTask的nullish删除或BinaryField转换。
func timelineUnwrapRaw(value any) (any, any) {
	switch v := value.(type) {
	case map[string]any:
		if len(v) == 1 {
			if payload, ok := v["__etvInvalidUtf8V1"].(map[string]any); ok && len(payload) == 2 {
				replacement, rOk := payload["replacement"].(string)
				encoded, bOk := payload["rawBase64"].(string)
				if rOk && bOk && strings.HasPrefix(replacement, "s:") && strings.HasPrefix(encoded, "b64:") {
					if decoded, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(encoded, "b64:")); err == nil {
						raw := map[string]any{}
						for i, b := range decoded {
							raw[strconv.Itoa(i)] = int(b)
						}
						return strings.TrimPrefix(replacement, "s:"), raw
					}
				}
			}
		}
		fixed, raw := map[string]any{}, map[string]any{}
		for key, x := range v {
			a, b := timelineUnwrapRaw(x)
			fixed[key] = a
			if b != nil {
				raw[key] = b
			}
		}
		if len(raw) == 0 {
			return fixed, nil
		}
		return fixed, raw
	case []any:
		fixed := make([]any, len(v))
		raw := map[string]any{}
		for i, x := range v {
			a, b := timelineUnwrapRaw(x)
			fixed[i] = a
			if b != nil {
				raw[strconv.Itoa(i)] = b
			}
		}
		if len(raw) == 0 {
			return fixed, nil
		}
		return fixed, raw
	default:
		return value, nil
	}
}

func timelineIFDWarning(output, stage string, retry bool) bool {
	return history.IFDWarning(output, stage, retry)
}

// 只允许覆盖当前任务的独占暂存副本，拒绝链接，禁止意外创建文件。
func replaceHistoryStage(path string, b []byte) error {
	f, err := os.OpenFile(path, os.O_WRONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok || !info.Mode().IsRegular() || st.Nlink != 1 {
		return errors.New("UNSAFE_TIMELINE_FILE")
	}
	if err = f.Truncate(0); err != nil {
		return err
	}
	if _, err = f.Write(b); err != nil {
		return err
	}
	return f.Sync()
}

// OriginalDates 只读原片指定的 EXIF 字段。按返回路径关联，不能按顺序回填。
// 单文件读取异常或扫描期间有变更时不返回日期，由原队列做完整复核。
func (s *WorkerTimelineFiles) OriginalDates(ctx context.Context, paths []string) (map[string]string, error) {
	args := []string{"-j", "-n", "-G0:1", "-EXIF:DateTimeOriginal", "-Error", "--"}
	signatures := map[string]string{}
	for _, path := range paths {
		if !filepath.IsAbs(path) || strings.ContainsAny(path, "\r\n\x00") {
			continue
		}
		if sig, err := s.WorkerTimelineSignature(ctx, path); err == nil {
			signatures[path] = sig
			args = append(args, path)
		}
	}
	dates := map[string]string{}
	if len(signatures) == 0 {
		return dates, nil
	}
	raw, err := s.timelineTool(ctx, args...)
	var rows []map[string]any
	if e := json.Unmarshal(raw, &rows); e != nil {
		return nil, e
	}
	if err != nil && len(rows) == 0 {
		return nil, err
	}
	for _, row := range rows {
		path, _ := row["SourceFile"].(string)
		before, ok := signatures[path]
		if !ok || row["ExifTool:Error"] != nil || row["Error"] != nil {
			continue
		}
		if after, e := s.WorkerTimelineSignature(ctx, path); e == nil && before == after {
			dates[path], _ = row["EXIF:ExifIFD:DateTimeOriginal"].(string)
		}
	}
	return dates, nil
}

// RemoteOriginalDate 只采信存在的日期。签名变化、传输中断和截断均交给完整读取。
func (s *WorkerTimelineFiles) RemoteOriginalDate(ctx context.Context, id, path string) string {
	if !filepath.IsAbs(path) || strings.ContainsAny(path, "\r\n\x00") {
		return ""
	}
	var before string
	out := history.Try(ctx, id, history.AuditDate, func() ([]byte, error) {
		var err error
		before, err = s.WorkerTimelineSignature(ctx, path)
		if err != nil {
			return nil, err
		}
		return history.Prefix(path)
	}, 65)
	if len(out) < 2 || out[0] != 1 {
		return ""
	}
	after, err := s.WorkerTimelineSignature(ctx, path)
	if err != nil || after != before {
		return ""
	}
	return string(out[1:])
}

func timelineStageExtension(ext string, kind any) string {
	switch kind {
	case "JPEG":
		if !strings.EqualFold(ext, ".jpg") && !strings.EqualFold(ext, ".jpeg") {
			return ".jpg"
		}
	case "PNG":
		if !strings.EqualFold(ext, ".png") {
			return ".png"
		}
	}
	return ext
}
