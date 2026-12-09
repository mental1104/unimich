package storage

import (
	"context"
	"github.com/mental1104/immich/server/internal/ports"
	"os"
	"syscall"
)

// WorkerIphoneFingerprintFiles 复用已有只读流式SHA1，独立暴露原仓库所需inode快照；构造不扫描文件。
type WorkerIphoneFingerprintFiles struct{}

// StatWorkerIphoneFingerprint 在ctx下执行真实stat，保留Node的浮点毫秒精度；非普通文件由业务按原错误码拒绝。
func (WorkerIphoneFingerprintFiles) StatWorkerIphoneFingerprint(ctx context.Context, path string) (ports.WorkerIphoneFingerprintStat, error) {
	return workerLibraryRead(ctx, false, func() (ports.WorkerIphoneFingerprintStat, error) {
		stat, err := os.Stat(path)
		if err != nil {
			return ports.WorkerIphoneFingerprintStat{}, err
		}
		value := stat.Sys().(*syscall.Stat_t)
		mtime := stat.ModTime()
		return ports.WorkerIphoneFingerprintStat{Size: stat.Size(), MtimeMS: float64(mtime.Unix())*1000 + float64(mtime.Nanosecond())/1e6, Inode: value.Ino, Regular: stat.Mode().IsRegular()}, nil
	})
}

// HashWorkerIphoneFingerprint 借用已验证的真实文件SHA1实现，不分配与文件大小相等的内存，不写原片。
func (WorkerIphoneFingerprintFiles) HashWorkerIphoneFingerprint(ctx context.Context, path string) ([]byte, error) {
	return (&WorkerLibraryFiles{}).HashWorkerLibrary(ctx, path)
}
