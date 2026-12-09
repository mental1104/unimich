package metadata

import (
	"bytes"
	"context"
	"crypto/sha1"
	"crypto/sha256"
	_ "embed"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os/exec"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
	"golang.org/x/text/collate"
	"golang.org/x/text/language"
)

// workerIphoneReferenceExifArguments 保存实际原ReadRawTask参数，独立进程不加载MWG，不能复用已加载MWG的池。
//
//go:embed worker_iphone_references_exif_args.json
var workerIphoneReferenceExifArguments []byte

// WorkerIphoneReferenceReader 复用ExifTool二进制与只读文件端口，产生真实严格编码/元数据证据。
type WorkerIphoneReferenceReader struct {
	exif  *WorkerMetadataExif
	files ports.WorkerIphoneReferenceImageFiles
	args  []string
}

// NewWorkerIphoneReferenceReader 为exif/files装配原ReadRaw参数，不启动进程或扫描目录。
func NewWorkerIphoneReferenceReader(exif *WorkerMetadataExif, files ports.WorkerIphoneReferenceImageFiles) (*WorkerIphoneReferenceReader, error) {
	if exif == nil || files == nil {
		return nil, errors.New("invalid reference image reader dependencies")
	}
	var value struct {
		Args []string `json:"args"`
	}
	if err := json.Unmarshal(workerIphoneReferenceExifArguments, &value); err != nil {
		return nil, err
	}
	return &WorkerIphoneReferenceReader{exif: exif, files: files, args: value.Args}, nil
}

// workerIphoneReferenceObject 保留原JSON对象插入顺序，使localeCompare相等的键继续沿原稳定排序。
type workerIphoneReferenceObject struct {
	keys   []string
	values map[string]any
}

// set 覆盖已有键不改变位置，新键追加；最后JSON输出仍单独应用JS整数索引枚举规则。
func (o *workerIphoneReferenceObject) set(key string, value any) {
	if _, ok := o.values[key]; !ok {
		o.keys = append(o.keys, key)
	}
	o.values[key] = value
}

// workerIphoneReferenceDecode 从真实JSON token保留对象键顺序，值只使用JSON可表达类型。
func workerIphoneReferenceDecode(decoder *json.Decoder) (any, error) {
	token, err := decoder.Token()
	if err != nil {
		return nil, err
	}
	if delimiter, ok := token.(json.Delim); ok {
		switch delimiter {
		case '{':
			out := &workerIphoneReferenceObject{values: map[string]any{}}
			for decoder.More() {
				key, err := decoder.Token()
				if err != nil {
					return nil, err
				}
				value, err := workerIphoneReferenceDecode(decoder)
				if err != nil {
					return nil, err
				}
				out.set(key.(string), value)
			}
			_, err = decoder.Token()
			return out, err
		case '[':
			out := []any{}
			for decoder.More() {
				value, err := workerIphoneReferenceDecode(decoder)
				if err != nil {
					return nil, err
				}
				out = append(out, value)
			}
			_, err = decoder.Token()
			return out, err
		default:
			return nil, errors.New("invalid reference metadata JSON")
		}
	}
	return token, nil
}

// workerIphoneReferenceUnwrap 仅解开原RawTask的无效UTF8信封；不做ReadTask的nullish/BinaryField业务转换。
func workerIphoneReferenceUnwrap(value any) (any, any) {
	switch v := value.(type) {
	case *workerIphoneReferenceObject:
		if len(v.keys) == 1 {
			if envelope, ok := v.values["__etvInvalidUtf8V1"].(*workerIphoneReferenceObject); ok && len(envelope.keys) == 2 {
				replacement, a := envelope.values["replacement"].(string)
				encoded, b := envelope.values["rawBase64"].(string)
				if a && b && strings.HasPrefix(replacement, "s:") && strings.HasPrefix(encoded, "b64:") {
					raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(encoded, "b64:"))
					if err == nil {
						tree := &workerIphoneReferenceObject{values: map[string]any{}}
						for i, b := range raw {
							tree.set(strconv.Itoa(i), float64(b))
						}
						return strings.TrimPrefix(replacement, "s:"), tree
					}
				}
			}
		}
		out := &workerIphoneReferenceObject{values: map[string]any{}}
		tree := &workerIphoneReferenceObject{values: map[string]any{}}
		for _, key := range v.keys {
			fixed, raw := workerIphoneReferenceUnwrap(v.values[key])
			out.set(key, fixed)
			if raw != nil {
				tree.set(key, raw)
			}
		}
		if len(tree.keys) == 0 {
			return out, nil
		}
		return out, tree
	case []any:
		out := make([]any, len(v))
		tree := &workerIphoneReferenceObject{values: map[string]any{}}
		for i, item := range v {
			fixed, raw := workerIphoneReferenceUnwrap(item)
			out[i] = fixed
			if raw != nil {
				tree.set(strconv.Itoa(i), raw)
			}
		}
		if len(tree.keys) == 0 {
			return out, nil
		}
		return out, tree
	default:
		return value, nil
	}
}

// rawTags 在ctx下按原两分钟上限读取实际分组标签，保留RawTask的UTF8和错误/警告处理。
func (r *WorkerIphoneReferenceReader) rawTags(ctx context.Context, path string) (*workerIphoneReferenceObject, error) {
	if strings.ContainsAny(path, "\r\n\x00") {
		return nil, errors.New("invalid ExifTool source path")
	}
	args := append([]string(nil), r.args...)
	found := false
	for i, value := range args {
		if value == "/__UNIMICH_SOURCE_FILE__" {
			args[i] = path
			found = true
		}
	}
	if !found {
		return nil, errors.New("reference ExifTool source argument missing")
	}
	args = append(args, "-ignoreMinorErrors")
	child, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	command := exec.CommandContext(child, r.exif.binary, args...)
	stdout, stderr := &bytes.Buffer{}, &bytes.Buffer{}
	command.Stdout = stdout
	command.Stderr = stderr
	runErr := command.Run()
	if child.Err() != nil {
		return nil, child.Err()
	}
	value, err := workerIphoneReferenceDecode(json.NewDecoder(bytes.NewReader(stdout.Bytes())))
	if err != nil {
		if runErr != nil {
			return nil, runErr
		}
		return nil, err
	}
	rows, ok := value.([]any)
	if !ok || len(rows) != 1 {
		return nil, errors.New("invalid reference ExifTool JSON")
	}
	fixed, invalid := workerIphoneReferenceUnwrap(rows[0])
	tags, ok := fixed.(*workerIphoneReferenceObject)
	if !ok {
		return nil, errors.New("invalid reference ExifTool tags")
	}
	// 原Task将这四个标签及stderr诊断合并为errors/warnings；任一非空都拒绝建立等价证据。
	for _, key := range []string{"Error", "ExifTool:Error", "Warning", "ExifTool:Warning"} {
		if value, ok := tags.values[key]; ok && value != nil {
			if text, ok := value.(string); !ok || strings.TrimSpace(text) != "" {
				return nil, errors.New("Backup reference metadata has warnings")
			}
		}
	}
	for _, line := range strings.Split(stderr.String(), "\n") {
		lower := strings.ToLower(line)
		if strings.Contains(lower, "warning:") || strings.Contains(lower, "error:") {
			return nil, errors.New("Backup reference metadata has warnings")
		}
	}
	if runErr != nil {
		return nil, runErr
	}
	tags.set("errors", []any{})
	tags.set("warnings", []any{})
	if invalid != nil {
		tags.set("invalidUtf8Bytes", invalid)
	}
	return tags, nil
}

// workerIphoneReferenceQuote 沿JSON.stringify只转义引号、反斜杠和控制字符，保留HTML及U+2028/U+2029字节。
func workerIphoneReferenceQuote(out *bytes.Buffer, value string) {
	out.WriteByte('"')
	for _, r := range value {
		switch r {
		case '"', '\\':
			out.WriteByte('\\')
			out.WriteRune(r)
		case '\b':
			out.WriteString(`\b`)
		case '\f':
			out.WriteString(`\f`)
		case '\n':
			out.WriteString(`\n`)
		case '\r':
			out.WriteString(`\r`)
		case '\t':
			out.WriteString(`\t`)
		default:
			if r < 0x20 {
				fmt.Fprintf(out, `\u%04x`, r)
			} else {
				out.WriteRune(r)
			}
		}
	}
	out.WriteByte('"')
}

// workerIphoneReferenceIndex 识别JS枚举时会优先排序的规范数组索引键，4294967295不是合法索引。
func workerIphoneReferenceIndex(key string) (uint64, bool) {
	value, err := strconv.ParseUint(key, 10, 32)
	return value, err == nil && value < 4294967295 && strconv.FormatUint(value, 10) == key
}

// workerIphoneReferenceCanonical 沿原localeCompare稳定排序对象，保留数组顺序和JS数值/整数键的序列化形态。
func workerIphoneReferenceCanonical(out *bytes.Buffer, value any, sorter *collate.Collator) error {
	switch v := value.(type) {
	case nil:
		out.WriteString("null")
	case bool:
		if v {
			out.WriteString("true")
		} else {
			out.WriteString("false")
		}
	case string:
		workerIphoneReferenceQuote(out, v)
	case float64:
		if v == 0 {
			out.WriteByte('0')
		} else if math.IsInf(v, 0) || math.IsNaN(v) {
			out.WriteString("null")
		} else {
			raw, _ := json.Marshal(v)
			out.Write(raw)
		}
	case []any:
		out.WriteByte('[')
		for i, item := range v {
			if i > 0 {
				out.WriteByte(',')
			}
			if err := workerIphoneReferenceCanonical(out, item, sorter); err != nil {
				return err
			}
		}
		out.WriteByte(']')
	case *workerIphoneReferenceObject:
		keys := append([]string(nil), v.keys...)
		sort.SliceStable(keys, func(i, j int) bool {
			a, ai := workerIphoneReferenceIndex(keys[i])
			b, bi := workerIphoneReferenceIndex(keys[j])
			if ai && bi {
				return a < b
			}
			if ai != bi {
				return ai
			}
			return sorter.CompareString(keys[i], keys[j]) < 0
		})
		out.WriteByte('{')
		for i, key := range keys {
			if i > 0 {
				out.WriteByte(',')
			}
			workerIphoneReferenceQuote(out, key)
			out.WriteByte(':')
			if err := workerIphoneReferenceCanonical(out, v.values[key], sorter); err != nil {
				return err
			}
		}
		out.WriteByte('}')
	default:
		return errors.New("unsupported reference metadata JSON value")
	}
	return nil
}

// workerIphoneReferenceMetadataHash 仅忽略原明确排除字段，保留shared以外关键词、未知字段及无效UTF8字节证据。
func workerIphoneReferenceMetadataHash(tags *workerIphoneReferenceObject) (string, error) {
	fields := &workerIphoneReferenceObject{values: map[string]any{}}
	excluded := map[string]bool{"SourceFile": true, "errors": true, "warnings": true, "IPTC:CodedCharacterSet": true, "XMP:XMP-x:XMPToolkit": true}
	for _, key := range tags.keys {
		if excluded[key] || regexp.MustCompile(`^(File|System|Composite|ExifTool)(:|$)`).MatchString(key) || regexp.MustCompile(`^MPF:.*:MPImageStart$`).MatchString(key) {
			continue
		}
		value := tags.values[key]
		if key == "IPTC:Keywords" || key == "XMP:XMP-dc:Subject" {
			items, ok := value.([]any)
			if !ok {
				items = []any{value}
			}
			kept := []any{}
			for _, item := range items {
				if text, ok := item.(string); !ok || text != "shared" {
					kept = append(kept, item)
				}
			}
			if len(kept) > 0 {
				fields.set(key, kept)
			}
			continue
		}
		fields.set(key, value)
	}
	var encoded bytes.Buffer
	if err := workerIphoneReferenceCanonical(&encoded, fields, collate.New(language.English)); err != nil {
		return "", err
	}
	sum := sha256.Sum256(encoded.Bytes())
	return hex.EncodeToString(sum[:]), nil
}

// ReadWorkerIphoneReferenceImage 严格按lstat→realpath→完整字节→原RawExifTool→lstat顺序取得证据，不写原片。
func (r *WorkerIphoneReferenceReader) ReadWorkerIphoneReferenceImage(ctx context.Context, path string) (ports.WorkerIphoneReferenceImage, error) {
	before, err := r.files.LstatWorkerIphoneReferenceImage(ctx, path)
	if err != nil {
		return ports.WorkerIphoneReferenceImage{}, err
	}
	if !before.Regular || before.Size > 64*1024*1024 {
		return ports.WorkerIphoneReferenceImage{}, errors.New("Unsafe backup reference file")
	}
	actual, err := r.files.RealpathWorkerIphoneReferenceImage(ctx, path)
	if err != nil {
		return ports.WorkerIphoneReferenceImage{}, err
	}
	if actual != path {
		return ports.WorkerIphoneReferenceImage{}, errors.New("Unsafe backup reference file")
	}
	data, err := r.files.ReadWorkerIphoneReferenceFile(ctx, path)
	if err != nil {
		return ports.WorkerIphoneReferenceImage{}, err
	}
	tags, err := r.rawTags(ctx, path)
	if err != nil {
		return ports.WorkerIphoneReferenceImage{}, err
	}
	format, hasFormat := tags.values["File:FileType"].(string)
	if hasFormat && format != "JPEG" && format != "PNG" && format != "HEIC" && format != "HEIF" {
		return ports.WorkerIphoneReferenceImage{}, &ports.WorkerIphoneReferenceUnsupportedImage{}
	}
	image, ok := tags.values["File:ImageDataHash"].(string)
	if !ok || !regexp.MustCompile(`(?i)^[a-f\d]{64}$`).MatchString(image) {
		return ports.WorkerIphoneReferenceImage{}, errors.New("Missing backup image checksum")
	}
	after, err := r.files.LstatWorkerIphoneReferenceImage(ctx, path)
	if err != nil {
		return ports.WorkerIphoneReferenceImage{}, err
	}
	if before.Signature != after.Signature {
		return ports.WorkerIphoneReferenceImage{}, errors.New("Backup reference file changed during reading")
	}
	encoded, err := domain.WorkerIphoneReferenceEncodedFingerprint(data)
	if err != nil {
		if err.Error() == "Unsupported backup reference image" {
			return ports.WorkerIphoneReferenceImage{}, &ports.WorkerIphoneReferenceUnsupportedImage{Cause: err}
		}
		return ports.WorkerIphoneReferenceImage{}, err
	}
	if (format == "HEIC" || format == "HEIF") && domain.BackupImageExtension(data) != "heic" {
		return ports.WorkerIphoneReferenceImage{}, &ports.WorkerIphoneReferenceUnsupportedImage{}
	}
	metadata, err := workerIphoneReferenceMetadataHash(tags)
	if err != nil {
		return ports.WorkerIphoneReferenceImage{}, err
	}
	checksum := sha1.Sum(data)
	return ports.WorkerIphoneReferenceImage{Checksum: hex.EncodeToString(checksum[:]), Image: image + ":" + encoded, Metadata: metadata, Size: int64(len(data)), Signature: before.Signature}, nil
}
