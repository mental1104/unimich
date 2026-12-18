package main

import (
	"errors"
	"os"
	"os/exec"
	"syscall"
)

// 仅当本服务已断开且内核明确返回 ENOTCONN 时尝试正常卸载，忙时留到下一轮。
func mounted(dir string, repair bool) (bool, error) {
	data, err := os.ReadFile("/proc/mounts")
	if err != nil {
		return false, err
	}
	present, err := mountIdentity(string(data), dir, os.Getuid())
	if err != nil || !present {
		return false, err
	}
	var st syscall.Statfs_t
	if err := syscall.Statfs(dir, &st); err != nil {
		if !repair || !errors.Is(err, syscall.ENOTCONN) {
			return false, err
		}
		if err := exec.Command("fusermount", "-u", dir).Run(); err != nil {
			return false, err
		}
		return mounted(dir, false)
	}
	if st.Type != 0x65735546 {
		return false, os.ErrInvalid
	}
	return true, nil
}
