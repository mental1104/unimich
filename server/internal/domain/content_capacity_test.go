package domain

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"hash/crc32"
	"image"
	"image/png"
	"math/rand"
	"testing"
)

// TestContentLargeMetadataWholeFile 以可解码 PNG 和有界大文本元数据验证容量退回不丢字节。
// t 同时检查旧恢复上限、完整摘要、流式一致性和版本校验，不把不同元数据文件混为同一身份。
func TestContentLargeMetadataWholeFile(t *testing.T) {
	var encoded bytes.Buffer
	if err := png.Encode(&encoded, image.NewNRGBA(image.Rect(0, 0, 1, 1))); err != nil {
		t.Fatal(err)
	}
	metadata := append([]byte("synthetic\x00"), make([]byte, 2*1024*1024)...)
	random := rand.New(rand.NewSource(1))
	for i := len("synthetic\x00"); i < len(metadata); i++ {
		metadata[i] = byte(32 + random.Intn(95))
	}
	chunk := make([]byte, 12+len(metadata))
	binary.BigEndian.PutUint32(chunk, uint32(len(metadata)))
	copy(chunk[4:8], "tEXt")
	copy(chunk[8:], metadata)
	binary.BigEndian.PutUint32(chunk[len(chunk)-4:], crc32.ChecksumIEEE(chunk[4:len(chunk)-4]))
	data := append(bytes.Clone(encoded.Bytes()[:encoded.Len()-12]), chunk...)
	data = append(data, encoded.Bytes()[encoded.Len()-12:]...)
	if _, err := png.Decode(bytes.NewReader(data)); err != nil {
		t.Fatal("Synthetic PNG must remain decodable")
	}
	if _, err := CreateBackupSelfRecovery(data); !errors.Is(err, errBackupRecoveryTooLarge) {
		t.Fatal("Legacy capacity boundary changed")
	}
	e, err := InspectContent(data)
	sum := sha256.Sum256(data)
	if err != nil || e.Kind != "whole-file" || len(e.Recovery) != 0 || e.Fingerprint != hex.EncodeToString(sum[:]) {
		t.Fatal("Oversized metadata lost full-file identity")
	}
	restored, err := VerifyContentVersion(data, e)
	if err != nil || !bytes.Equal(restored, data) {
		t.Fatal("Full-file version lost original bytes")
	}
	stream, err := InspectContentStream(context.Background(), bytes.NewReader(data))
	if err != nil || stream.Kind != e.Kind || stream.Fingerprint != e.Fingerprint {
		t.Fatal("Stream capacity policy differs")
	}
	changed := bytes.Clone(data)
	changed[encoded.Len()-12+8+len("synthetic\x00")] ^= 1
	start := encoded.Len() - 12
	binary.BigEndian.PutUint32(changed[start+len(chunk)-4:], crc32.ChecksumIEEE(changed[start+4:start+len(chunk)-4]))
	other, err := InspectContent(changed)
	if err != nil || other.Fingerprint == e.Fingerprint {
		t.Fatal("Whole-file fallback collapsed distinct metadata")
	}
}

// TestHEIFURIItemBoundaries 仅允许有终止符的非空 uri_type，未知类型仍拒绝，URI 不被标成可剥离元数据。
// t 使用合成 iinf/infe，不访问网络或真实照片。
func TestHEIFURIItemBoundaries(t *testing.T) {
	for _, sample := range []struct {
		name, kind string
		suffix     []byte
		accepted   bool
	}{
		{"uri", "uri ", []byte("urn:synthetic\x00"), true},
		{"empty-uri", "uri ", []byte{0}, false},
		{"unterminated-uri", "uri ", []byte("urn:synthetic"), false},
		{"trailing-uri", "uri ", []byte("urn:synthetic\x00x"), false},
		{"unknown", "xxxx", nil, false},
	} {
		t.Run(sample.name, func(t *testing.T) {
			// 两条内部项：一条 HEVC 图像和一条待测描述项；只核验条目结构边界。
			imageItem := syntheticHEIFItem(1, "hvc1", nil)
			extra := syntheticHEIFItem(2, sample.kind, sample.suffix)
			data := append([]byte{0, 0, 0, 0, 0, 2}, imageItem...)
			data = append(data, extra...)
			accepted, metadata := acceptedHEIFURI(data)
			if accepted != sample.accepted || metadata {
				t.Fatal("URI boundary or protected-content classification differs")
			}
		})
	}
}

// syntheticHEIFItem 为 id 构造 v2 infe；kind 为四字节类型码，suffix 为类型专有的有界测试字段。
// 返回独立编码缓冲区，不将该夹具用于图像内容正确性证明。
func syntheticHEIFItem(id uint16, kind string, suffix []byte) []byte {
	data := make([]byte, 21)
	copy(data[4:8], "infe")
	data[8] = 2
	binary.BigEndian.PutUint16(data[12:14], id)
	copy(data[16:20], kind)
	data = append(data, suffix...)
	binary.BigEndian.PutUint32(data, uint32(len(data)))
	return data
}

// acceptedHEIFURI 将 data 的严格格式短路转换为测试布尔值，并返回第二项是否被错误地视为元数据。
// 未预期 panic 必须重新抛出，不能让程序错误冒充合法格式拒绝。
func acceptedHEIFURI(data []byte) (accepted, metadata bool) {
	defer func() {
		if failure := recover(); failure != nil {
			if _, ok := failure.(backupHEIFInvalid); !ok {
				panic(failure)
			}
			accepted = false
		}
	}()
	items := (&heifParser{data: data}).items(heifBox{kind: "iinf", data: 0, end: len(data)})
	return true, items[2].metadata
}
