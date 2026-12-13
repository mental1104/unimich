package domain

import (
	"context"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/hex"
	"io"
)

// InspectContentStream 从 reader 的当前位置读取至 EOF；ctx 取消终止读取，返回完整文件证据。
// 只有可解析的小图像进入内存；视频、RAW 及大文件流式计算完整摘要，不随文件大小增长内存。
func InspectContentStream(ctx context.Context, reader io.Reader) (ContentEvidence, error) {
	return inspectStream(ctx, reader, false)
}

// InspectUploadStream 保留普通上传兼容性。图片解析失败只提供文件摘要，内容门禁仍会重新检查。
func InspectUploadStream(ctx context.Context, reader io.Reader) (ContentEvidence, error) {
	return inspectStream(ctx, reader, true)
}

func inspectStream(ctx context.Context, reader io.Reader, upload bool) (ContentEvidence, error) {
	input := &contentContextReader{ctx: ctx, reader: reader}
	// HEIF ftyp 最多包含 64 个兼容 brand，加上扩展头仍不足 512 字节。
	prefix := make([]byte, 512)
	n, err := io.ReadFull(input, prefix)
	if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
		return ContentEvidence{}, err
	}
	prefix = prefix[:n]
	one, two := sha1.New(), sha256.New()
	writer := io.MultiWriter(one, two)
	_, _ = writer.Write(prefix)
	size := int64(n)
	if BackupSnapshotCandidate(prefix) {
		remaining, err := io.ReadAll(io.LimitReader(input, int64(backupImageLimit)+1-int64(n)))
		if err != nil {
			return ContentEvidence{}, err
		}
		if len(remaining)+n <= backupImageLimit {
			data := append(prefix, remaining...)
			evidence, err := InspectContent(data)
			if err != nil && upload {
				_, _ = writer.Write(remaining)
				return ContentEvidence{FileSHA1: one.Sum(nil), FileSHA256: two.Sum(nil), Size: int64(len(data))}, nil
			}
			return evidence, err
		}
		_, _ = writer.Write(remaining)
		size += int64(len(remaining))
	}
	more, err := io.Copy(writer, input)
	if err != nil {
		return ContentEvidence{}, err
	}
	size += more
	if size == 0 {
		if upload {
			return ContentEvidence{}, nil
		}
		return InspectContent(nil)
	}
	return ContentEvidence{Version: ContentFingerprintVersion, Kind: "whole-file", Format: "binary",
		Fingerprint: hex.EncodeToString(two.Sum(nil)), FileSHA1: one.Sum(nil), FileSHA256: two.Sum(nil), Size: size}, nil
}

// contentContextReader 为单次顺序读取借用 ctx/reader，不关闭调用者的流。
type contentContextReader struct {
	ctx    context.Context
	reader io.Reader
}

// Read 在每次读取 buffer 前检查取消；底层文件读取失败原样传给调用者。
func (r *contentContextReader) Read(buffer []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.reader.Read(buffer)
}
