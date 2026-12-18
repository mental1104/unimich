package main

import (
	"fmt"
	"os"
	"strings"
)

// 只有当前用户的只读 UUID 挂载可以复用。普通目录和同名的其他文件系统不能视为就绪。
func mountIdentity(table, dir string, uid int) (bool, error) {
	for _, line := range strings.Split(table, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 4 || fields[1] != dir {
			continue
		}
		options := "," + fields[3] + ","
		if fields[0] != "unimich" || fields[2] != "fuse.unimich" || !strings.Contains(options, ",ro,") || !strings.Contains(options, fmt.Sprintf(",user_id=%d,", uid)) {
			return false, os.ErrPermission
		}
		return true, nil
	}
	return false, nil
}
