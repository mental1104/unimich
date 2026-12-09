package storage

import (
	"errors"
	"path/filepath"
	"strings"
)

// WorkerMediaPaths 借用不变的媒体根，复用原StorageCore派生文件的目录散列和持久化旧命名。
type WorkerMediaPaths struct{ root string }

// NewWorkerMediaPaths 要求已解析的绝对root，构造不创建目录、不探测或移动任何文件。
func NewWorkerMediaPaths(root string) (*WorkerMediaPaths, error) {
	if !filepath.IsAbs(root) {
		return nil, errors.New("absolute worker media root required")
	}
	return &WorkerMediaPaths{filepath.Clean(root)}, nil
}

// WorkerMediaFolder 返回原folder（如thumbs、encoded-video）在当前根下的路径，不随品牌改名。
func (p *WorkerMediaPaths) WorkerMediaFolder(folder string) string {
	return filepath.Join(p.root, folder)
}

// nested 根据原ASCII文件名的前两组字符散列；调用者传入数据库UUID及合法格式，不新增随机身份。
func (p *WorkerMediaPaths) nested(folder, owner, name string) string {
	first, second := name, ""
	if len(first) > 2 {
		first = first[:2]
	}
	if len(name) > 2 {
		second = name[2:]
		if len(second) > 2 {
			second = second[:2]
		}
	}
	return filepath.Join(p.root, folder, owner, first, second, name)
}

// WorkerImagePath 返回id/owner/fileType/format及edited对应的原派生文件路径，仅计算不写盘。
func (p *WorkerMediaPaths) WorkerImagePath(id, owner, fileType, format string, edited bool) string {
	suffix := ""
	if edited {
		suffix = "_edited"
	}
	return p.nested("thumbs", owner, id+"_"+fileType+suffix+"."+format)
}

// WorkerEncodedVideoPath 返回资产id在owner下的原mp4缓存路径，不用于临时HLS会话。
func (p *WorkerMediaPaths) WorkerEncodedVideoPath(id, owner string) string {
	return p.nested("encoded-video", owner, id+".mp4")
}

// WorkerPersonThumbnailPath 返回owner的人物group版本固定jpeg路径，不把共享组当作共享文件。
func (p *WorkerMediaPaths) WorkerPersonThumbnailPath(group, owner string) string {
	return p.nested("thumbs", owner, group+".jpeg")
}

// WorkerAndroidMotionPath 返回原uuid-MP.mp4散列路径，供元数据提取独立motion子资源使用。
func (p *WorkerMediaPaths) WorkerAndroidMotionPath(uuid, owner string) string {
	return p.nested("encoded-video", owner, uuid+"-MP.mp4")
}

// WorkerIsAndroidMotionPath 沿原字符串前缀规则判断path，不将其误当安全边界或删除授权。
func (p *WorkerMediaPaths) WorkerIsAndroidMotionPath(path string) bool {
	return strings.HasPrefix(path, p.WorkerMediaFolder("encoded-video"))
}
