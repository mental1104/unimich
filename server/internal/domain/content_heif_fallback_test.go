package domain

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"testing"
)

// TestHEIFMissingConfigurationWholeFile 验证有界结构完整但缺 hvcC 的输入只获得整文件身份。
// t 同时断言无损读取、子图字节不可忽略、严格配方仍拒绝及其他结构错误不能退化。
func TestHEIFMissingConfigurationWholeFile(t *testing.T) {
	data := syntheticUnconfiguredHEIF(1, false)
	if _, _, err := inspectBackupHEIF(data); !errors.Is(err, errHEIFMissingConfiguration) {
		t.Fatalf("Missing configuration not distinguished: %v", err)
	}
	if _, err := CreateBackupSelfRecovery(data); !errors.Is(err, errHEIFMissingConfiguration) {
		t.Fatal("Unsupported image-body recipe accepted")
	}
	e, err := InspectContent(data)
	sum := sha256.Sum256(data)
	if err != nil || e.Kind != "whole-file" || e.Format != "binary" || len(e.Recovery) != 0 || e.Fingerprint != hex.EncodeToString(sum[:]) {
		t.Fatal("Full-file fallback lost bytes")
	}
	restored, err := VerifyContentVersion(data, e)
	if err != nil || !bytes.Equal(restored, data) {
		t.Fatal("Full-file recovery differs")
	}
	streamed, err := InspectContentStream(context.Background(), bytes.NewReader(data))
	if err != nil || streamed.Fingerprint != e.Fingerprint {
		t.Fatal("Stream fallback differs")
	}
	changed := bytes.Clone(data)
	changed[len(changed)-1] ^= 1
	other, err := InspectContent(changed)
	if err != nil || other.Fingerprint == e.Fingerprint {
		t.Fatal("Unconfigured image bytes collapsed")
	}
	for _, invalid := range [][]byte{data[:len(data)-1], append(bytes.Clone(data), syntheticHEIFBox("xxxx", nil)...)} {
		if _, err := InspectContent(invalid); err == nil || errors.Is(err, errHEIFMissingConfiguration) {
			t.Fatal("Malformed structure bypassed strict validation")
		}
	}
}

// syntheticHEIFBox 为 kind/字段 pieces 构造独立完整盒，供边界测试使用，不包含真实编码图像。
func syntheticHEIFBox(kind string, pieces ...[]byte) []byte {
	data := make([]byte, 8)
	copy(data[4:], kind)
	for _, piece := range pieces {
		data = append(data, piece...)
	}
	binary.BigEndian.PutUint32(data, uint32(len(data)))
	return data
}

// syntheticUnconfiguredHEIF 构造一个内部 idat、完整 extent 和 ispe 关联但无 hvcC 的最小容器。
// primary 指定主图 ID，subitem 为真时加入无载荷的缺配置子项；返回值不证明 HEVC 可解码。
func syntheticUnconfiguredHEIF(primary uint16, subitem bool) []byte {
	ftyp := syntheticHEIFBox("ftyp", []byte("heic\x00\x00\x00\x00"))
	hdlr := make([]byte, 24)
	copy(hdlr[8:], "pict")
	iinf := syntheticHEIFBox("iinf", []byte{0, 0, 0, 0, 0, 1}, syntheticHEIFItem(1, "hvc1", nil))
	pitmData := []byte{0, 0, 0, 0, 0, 1}
	binary.BigEndian.PutUint16(pitmData[4:], primary)
	pitm := syntheticHEIFBox("pitm", pitmData)
	ispe := syntheticHEIFBox("ispe", []byte{0, 0, 0, 0, 0, 0, 0, 1, 0, 0, 0, 1})
	ipma := syntheticHEIFBox("ipma", []byte{0, 0, 0, 0, 0, 0, 0, 1, 0, 1, 1, 1})
	if subitem {
		iinf = syntheticHEIFBox("iinf", []byte{0, 0, 0, 0, 0, 2}, syntheticHEIFItem(1, "hvc1", nil), syntheticHEIFItem(2, "hvc1", nil))
		ipma = syntheticHEIFBox("ipma", []byte{0, 0, 0, 0, 0, 0, 0, 2, 0, 1, 1, 1, 0, 2, 1, 1})
	}
	iprp := syntheticHEIFBox("iprp", syntheticHEIFBox("ipco", ispe), ipma)
	iloc := syntheticHEIFBox("iloc", []byte{1, 0, 0, 0, 0x44, 0, 0, 1, 0, 1, 0, 1, 0, 0, 0, 1, 0, 0, 0, 0, 0, 0, 0, 6})
	idat := syntheticHEIFBox("idat", []byte{0, 0, 0, 2, 0x26, 1})
	meta := syntheticHEIFBox("meta", []byte{0, 0, 0, 0}, syntheticHEIFBox("hdlr", hdlr), iinf, pitm, iprp, iloc, idat)
	return append(ftyp, meta...)
}

// TestHEIFUnlocatedSubitemBoundary 只允许缺配置子项无载荷时退化，主图缺载荷仍拒绝。
func TestHEIFUnlocatedSubitemBoundary(t *testing.T) {
	data := syntheticUnconfiguredHEIF(1, true)
	if e, err := InspectContent(data); err != nil || e.Kind != "whole-file" {
		t.Fatal("Incomplete subitem did not retain full-file identity")
	}
	if _, err := InspectContent(syntheticUnconfiguredHEIF(2, true)); err == nil || errors.Is(err, errHEIFMissingConfiguration) {
		t.Fatal("Missing primary payload bypassed structural validation")
	}
}
