package contentremote

import (
	"context"
	"encoding/binary"
	"errors"
	"io"

	"github.com/mental1104/immich/server/internal/domain"
)

// Serve 顺序处理r中的原片帧，将同一v1算法的回执写入w；ctx取消或协议截断终止会话。
// 仅在内存处理受支持小图像；不接受路径、不访问数据库、不在远端保存原片。
func Serve(ctx context.Context, r io.Reader, w io.Writer) error {
	for {
		var header [24]byte
		if _, err := io.ReadFull(r, header[:]); err != nil {
			if err == io.EOF {
				return nil
			}
			return err
		}
		size, recoverySize := binary.BigEndian.Uint64(header[8:16]), binary.BigEndian.Uint64(header[16:24])
		if string(header[:8]) != protocolMagic || size == 0 || size > 1<<50 || recoverySize > maxRecovery {
			return errors.New("Invalid remote content frame")
		}
		recovery := make([]byte, int(recoverySize))
		if _, err := io.ReadFull(r, recovery); err != nil {
			return err
		}
		input := &io.LimitedReader{R: r, N: int64(size)}
		evidence, err := inspect(ctx, input, recovery)
		// 已识别但不支持的图像仍排空当前帧，下一份文件不受解析偏移影响。
		if _, drainErr := io.Copy(io.Discard, input); drainErr != nil || input.N != 0 {
			return errors.New("Truncated remote content")
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		result := Result{Evidence: evidence}
		if err != nil {
			result = Result{Failure: "fingerprint-failed"}
		}
		result.Evidence.Recovery = nil
		if err = writeResult(w, result); err != nil {
			return err
		}
	}
}

// inspect 对r执行现有流式算法；recovery非空时先按旧配方恢复逻辑原片，超限拒绝。
// 返回完整逻辑文件证据或解析错误，ctx沿用任务取消语义。
func inspect(ctx context.Context, r io.Reader, recovery []byte) (domain.ContentEvidence, error) {
	if len(recovery) == 0 {
		return domain.InspectContentStream(ctx, r)
	}
	data, err := io.ReadAll(io.LimitReader(r, maxRecovery+1))
	if err != nil || len(data) > maxRecovery {
		return domain.ContentEvidence{}, errors.New("Invalid recovered content size")
	}
	restored, err := domain.RestoreBackupImage(data, recovery)
	if err != nil {
		return domain.ContentEvidence{}, err
	}
	return domain.InspectContent(restored)
}
