package domain

import (
	"bytes"
	"compress/gzip"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
)

const backupImageLimit = 64 * 1024 * 1024

// errBackupRecoveryTooLarge 区分合法图像的恢复配方超限与图像结构损坏。
// 原压缩配方上限保持不变；内容指纹可对该限制保守退回完整文件身份。
var errBackupRecoveryTooLarge = errors.New("Backup metadata recovery exceeds size limit")

// backupImagePiece 只引用源文件的连续片段；metadata表示可由恢复配方替换的原元数据。
type backupImagePiece struct {
	data     []byte
	metadata bool
}

// backupRecoveryPiece 保留原配方的bytes/literal联合类型，nil区分字段缺失与零长度。
type backupRecoveryPiece struct {
	Bytes   *int    `json:"bytes,omitempty"`
	Literal *string `json:"literal,omitempty"`
}

// backupRecoveryRecipe 是原v1 JPEG/PNG和v2 HEIC gzip JSON配方；摘要保护完整输出与编码结构。
type backupRecoveryRecipe struct {
	Version  int                   `json:"version"`
	Format   string                `json:"format,omitempty"`
	Checksum string                `json:"checksum"`
	Core     string                `json:"core"`
	Pieces   []backupRecoveryPiece `json:"pieces"`
}

// backupImageHash 返回data的SHA-256小写十六进制摘要，不修改输入。
func backupImageHash(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// BackupImageExtension 按data实际文件头返回png/heic/jpg，不信任客户端扩展名。
func BackupImageExtension(data []byte) string {
	if bytes.HasPrefix(data, []byte{137, 80, 78, 71, 13, 10, 26, 10}) {
		return "png"
	}
	if isBackupHEIF(data) {
		return "heic"
	}
	return "jpg"
}

// BackupSnapshotFormat 按原私有快照规则识别data；JPEG/PNG只检查魔数，HEIC必须先通过严格结构验证。
// 未知HEIC结构返回支持=false，其余格式也不生成快照；不会修改源字节。
func BackupSnapshotFormat(data []byte) (string, bool) {
	if bytes.HasPrefix(data, []byte{137, 80, 78, 71, 13, 10, 26, 10}) {
		return "png", true
	}
	if len(data) >= 4 && binary.BigEndian.Uint16(data) == 0xffd8 {
		return "jpg", true
	}
	if isBackupHEIF(data) {
		_, _, err := inspectBackupHEIF(data)
		return "heic", err == nil
	}
	return "", false
}

// BackupSnapshotCandidate 只按前缀判断是否需要原私有快照流程；结构验证由BackupSnapshotFormat继续完成。
func BackupSnapshotCandidate(data []byte) bool {
	return bytes.HasPrefix(data, []byte{137, 80, 78, 71, 13, 10, 26, 10}) || len(data) >= 4 && binary.BigEndian.Uint16(data) == 0xffd8 || isBackupHEIF(data)
}

// CreateBackupSelfRecovery 为完整原data建立自恢复配方，保留元数据字节与编码范围；失败时调用者仍保留私有完整快照。
func CreateBackupSelfRecovery(data []byte) ([]byte, error) {
	if len(data) > backupImageLimit {
		return nil, errors.New("Oversized backup recovery input")
	}
	heif := isBackupHEIF(data)
	var pieces []backupImagePiece
	var fingerprint string
	var err error
	if heif {
		pieces, fingerprint, err = inspectBackupHEIF(data)
	} else {
		pieces, err = backupRasterPieces(data)
	}
	if err != nil {
		return nil, err
	}
	core := make([]byte, 0, len(data))
	for _, piece := range pieces {
		if !piece.metadata {
			core = append(core, piece.data...)
		}
	}
	if !heif {
		fingerprint = backupImageHash(core)
	}
	sum := sha1.Sum(data)
	recipe := backupRecoveryRecipe{Version: 1, Checksum: hex.EncodeToString(sum[:]), Core: fingerprint, Pieces: []backupRecoveryPiece{}}
	if heif {
		recipe.Version = 2
		recipe.Format = "HEIC"
	}
	for _, piece := range pieces {
		item := backupRecoveryPiece{}
		if piece.metadata {
			literal := base64.StdEncoding.EncodeToString(piece.data)
			item.Literal = &literal
		} else {
			length := len(piece.data)
			item.Bytes = &length
		}
		recipe.Pieces = append(recipe.Pieces, item)
	}
	raw, err := json.Marshal(recipe)
	if err != nil {
		return nil, err
	}
	var compressed bytes.Buffer
	writer := gzip.NewWriter(&compressed)
	writer.Header.OS = 3
	if _, err = writer.Write(raw); err != nil {
		return nil, err
	}
	if err = writer.Close(); err != nil {
		return nil, err
	}
	if compressed.Len() > 1024*1024 {
		return nil, errBackupRecoveryTooLarge
	}
	return compressed.Bytes(), nil
}

// backupRasterPieces 按原逻辑拆分data中的JPEG/PNG元数据，保留编码、CRC和文件尾部；非法边界返回错误。
func backupRasterPieces(data []byte) ([]backupImagePiece, error) {
	if BackupImageExtension(data) == "png" {
		pieces := []backupImagePiece{{data[:8], false}}
		offset := 8
		for offset < len(data) {
			if len(pieces) > 4096 || offset+12 > len(data) {
				return nil, errors.New("Invalid backup PNG chunk")
			}
			length := int(binary.BigEndian.Uint32(data[offset:]))
			end := offset + 12 + length
			if end > len(data) {
				return nil, errors.New("Truncated backup PNG chunk")
			}
			kind := string(data[offset+4 : offset+8])
			valid := true
			for _, c := range []byte(kind) {
				if !(c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z') {
					valid = false
				}
			}
			if !valid || offset == 8 && (kind != "IHDR" || length != 13) {
				return nil, errors.New("Invalid backup PNG structure")
			}
			metadata := kind == "eXIf" || kind == "tEXt" || kind == "zTXt" || kind == "iTXt"
			pieces = append(pieces, backupImagePiece{data[offset:end], metadata})
			offset = end
			if kind == "IEND" {
				if length != 0 {
					return nil, errors.New("Invalid backup PNG end")
				}
				if offset < len(data) {
					pieces = append(pieces, backupImagePiece{data[offset:], false})
				}
				return pieces, nil
			}
		}
		return nil, errors.New("Missing backup PNG end")
	}
	if len(data) < 4 || binary.BigEndian.Uint16(data) != 0xffd8 {
		return nil, errors.New("Invalid recovery JPEG")
	}
	pieces := []backupImagePiece{{data[:2], false}}
	offset := 2
	for offset < len(data) {
		if len(pieces) > 4096 {
			return nil, errors.New("Backup JPEG has too many segments")
		}
		start := offset
		if data[offset] != 0xff {
			return nil, errors.New("Invalid recovery marker")
		}
		offset++
		for offset < len(data) && data[offset] == 0xff {
			offset++
		}
		if offset >= len(data) {
			return nil, errors.New("Truncated recovery JPEG")
		}
		marker := data[offset]
		offset++
		if marker == 0xda || marker == 0xd9 {
			pieces = append(pieces, backupImagePiece{data[start:], false})
			return pieces, nil
		}
		if offset+2 > len(data) {
			return nil, errors.New("Truncated recovery JPEG")
		}
		length := int(binary.BigEndian.Uint16(data[offset:]))
		if length < 2 || offset+length > len(data) {
			return nil, errors.New("Invalid recovery segment")
		}
		offset += length
		pieces = append(pieces, backupImagePiece{data[start:offset], marker >= 0xe0 && marker <= 0xef || marker == 0xfe})
	}
	return nil, errors.New("Missing recovery scan")
}

// RestoreBackupImage 用source编码字节和compressed原gzip配方恢复新缓冲区；任何结构、范围或SHA-1差异均失败。
// 输入只读且分别限制64MiB/1MiB，解压最多8MiB；不访问文件、网络或数据库。
func RestoreBackupImage(source, compressed []byte) ([]byte, error) {
	if len(source) > backupImageLimit || len(compressed) > 1024*1024 {
		return nil, errors.New("Oversized backup recovery input")
	}
	unzip, err := gzip.NewReader(bytes.NewReader(compressed))
	if err != nil {
		return nil, err
	}
	raw, err := io.ReadAll(io.LimitReader(unzip, 8*1024*1024+1))
	_ = unzip.Close()
	if err != nil {
		return nil, err
	}
	if len(raw) > 8*1024*1024 {
		return nil, errors.New("Backup recovery metadata exceeds size limit")
	}
	var recipe backupRecoveryRecipe
	if err = json.Unmarshal(raw, &recipe); err != nil {
		return nil, err
	}
	if recipe.Version != 1 && recipe.Version != 2 || recipe.Version == 2 && recipe.Format != "HEIC" || !backupDigestValid(recipe.Core, 64) || !backupDigestValid(recipe.Checksum, 40) || recipe.Pieces == nil {
		return nil, errors.New("Invalid backup recovery recipe")
	}
	for _, piece := range recipe.Pieces {
		if piece.Bytes != nil {
			if *piece.Bytes <= 0 {
				return nil, errors.New("Invalid backup recovery recipe")
			}
		} else if piece.Literal == nil {
			return nil, errors.New("Invalid backup recovery recipe")
		}
	}
	heif := isBackupHEIF(source)
	var pieces []backupImagePiece
	var fingerprint string
	if heif {
		pieces, fingerprint, err = inspectBackupHEIF(source)
	} else {
		pieces, err = backupRasterPieces(source)
	}
	if err != nil {
		return nil, err
	}
	core := make([]byte, 0, len(source))
	for _, p := range pieces {
		if !p.metadata {
			core = append(core, p.data...)
		}
	}
	if !heif {
		fingerprint = backupImageHash(core)
	}
	if (recipe.Version == 2) != heif || fingerprint != recipe.Core {
		return nil, errors.New("Backup recovery source image changed")
	}
	output := make([]byte, 0, len(source))
	offset := 0
	for _, piece := range recipe.Pieces {
		var chunk []byte
		if piece.Bytes != nil {
			length := *piece.Bytes
			if length > len(core)-offset {
				return nil, errors.New("Invalid backup recovery range")
			}
			chunk = core[offset : offset+length]
			offset += length
		} else {
			chunk = decodeBackupBase64(*piece.Literal)
		}
		if len(chunk) > backupImageLimit-len(output) {
			return nil, errors.New("Oversized restored backup")
		}
		output = append(output, chunk...)
	}
	checksum := sha1.Sum(output)
	if offset != len(core) || hex.EncodeToString(checksum[:]) != recipe.Checksum {
		return nil, errors.New("Restored backup checksum mismatch")
	}
	return output, nil
}

// backupDigestValid 要求value为原配方指定length的完整小写十六进制摘要。
func backupDigestValid(value string, length int) bool {
	if len(value) != length {
		return false
	}
	for _, c := range []byte(value) {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

// decodeBackupBase64 保留Node Buffer.from的宽松base64/base64url行为：忽略非字母并允许缺失padding。
func decodeBackupBase64(value string) []byte {
	clean := make([]byte, 0, len(value))
	for _, c := range []byte(value) {
		if c == '=' {
			break
		}
		if c == '-' {
			c = '+'
		}
		if c == '_' {
			c = '/'
		}
		if c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '+' || c == '/' {
			clean = append(clean, c)
		}
	}
	if len(clean)%4 == 1 {
		clean = clean[:len(clean)-1]
	}
	result, _ := base64.RawStdEncoding.DecodeString(string(clean))
	return result
}
