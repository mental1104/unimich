//go:build !linux

package storage

import (
	"context"
	"errors"
)

// ShareIdenticalFileRanges 不在非 Linux 平台推测文件系统能力。
func ShareIdenticalFileRanges(context.Context, string, string, []byte) (uint64, error) {
	return 0, errors.New("Btrfs range dedupe requires Linux")
}
