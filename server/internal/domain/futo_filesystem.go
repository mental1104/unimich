package domain

import "strings"

// FutoParent 返回原 POSIX dirname 的字面父路径；path 可为空或带重复斜杠，不提前清理路径。
func FutoParent(path string) string {
	trimmed := strings.TrimRight(path, "/")
	i := strings.LastIndexByte(trimmed, '/')
	if i < 0 {
		if strings.HasPrefix(path, "/") {
			return "/"
		}
		return "."
	}
	if i == 0 {
		return "/"
	}
	if i == 1 && strings.HasPrefix(path, "/") {
		return "//"
	}
	return trimmed[:i]
}

// FutoFilesystemItem 是原管理员文件浏览项，只包含绝对路径及 stat 后的目录标志，不读取文件内容。
type FutoFilesystemItem struct {
	Path        string `json:"path"`
	IsDirectory bool   `json:"isDirectory"`
}

// FutoFilesystemListing 保留原输入 path 和未清理的 dirname；items 按原 readdir 的字节序排列。
type FutoFilesystemListing struct {
	Parent string               `json:"parent"`
	Path   string               `json:"path"`
	Items  []FutoFilesystemItem `json:"items"`
}
