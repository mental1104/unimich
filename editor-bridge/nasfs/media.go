package main

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"

	"github.com/hanwen/go-fuse/v2/fs"
	"github.com/hanwen/go-fuse/v2/fuse"
)

var namePattern = regexp.MustCompile(`^([0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12})\.[a-z0-9]{1,10}$`)

type root struct {
	fs.Inode
	origin, key string
	client      *http.Client
}
type media struct {
	fs.Inode
	root *root
	id   string
	attr fuse.Attr
}

func (r *root) request(ctx context.Context, path, interval string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", r.origin+"/api/assets/"+path, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("x-api-key", r.key)
	if interval != "" {
		req.Header.Set("Range", interval)
	}
	return r.client.Do(req)
}

func (r *root) Getattr(_ context.Context, _ fs.FileHandle, out *fuse.AttrOut) syscall.Errno {
	out.Ino = 1
	out.Nlink = 2
	out.Mtime = 1
	out.Mode = syscall.S_IFDIR | 0500
	return 0
}

func (r *root) Lookup(ctx context.Context, name string, out *fuse.EntryOut) (*fs.Inode, syscall.Errno) {
	m := namePattern.FindStringSubmatch(name)
	if m == nil {
		return nil, syscall.ENOENT
	}
	id := m[1]
	res, err := r.request(ctx, id, "")
	if err != nil {
		return nil, syscall.EIO
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return nil, syscall.ENOENT
	}
	var a struct {
		ID, OriginalFileName string
		Offline              bool
		FileModifiedAt       time.Time
	}
	if json.NewDecoder(io.LimitReader(res.Body, 16<<20)).Decode(&a) != nil || a.ID != id || a.Offline || !strings.EqualFold(filepath.Ext(name), filepath.Ext(a.OriginalFileName)) {
		return nil, syscall.ENOENT
	}
	probe, err := r.request(ctx, id+"/original", "bytes=0-0")
	if err != nil {
		return nil, syscall.EIO
	}
	defer probe.Body.Close()
	var size uint64
	if _, err = fmt.Sscanf(probe.Header.Get("Content-Range"), "bytes 0-0/%d", &size); err != nil || probe.StatusCode != 206 || size == 0 {
		return nil, syscall.EIO
	}
	hash := sha256.Sum256([]byte(id))
	attr := fuse.Attr{Mode: syscall.S_IFREG | 0400, Size: size, Nlink: 1, Ino: binary.BigEndian.Uint64(hash[:8])>>1 | 2, Mtime: uint64(max(1, a.FileModifiedAt.Unix()))}
	out.Attr = attr
	return r.NewInode(ctx, &media{root: r, id: id, attr: attr}, fs.StableAttr{Mode: syscall.S_IFREG, Ino: attr.Ino}), 0
}
func (f *media) Getattr(_ context.Context, _ fs.FileHandle, out *fuse.AttrOut) syscall.Errno {
	out.Attr = f.attr
	return 0
}
func (f *media) Read(ctx context.Context, _ fs.FileHandle, dest []byte, off int64) (fuse.ReadResult, syscall.Errno) {
	if off < 0 {
		return nil, syscall.EINVAL
	}
	if uint64(off) >= f.attr.Size || len(dest) == 0 {
		return fuse.ReadResultData(nil), 0
	}
	dest = dest[:min(uint64(len(dest)), f.attr.Size-uint64(off))]
	span := fmt.Sprintf("%d-%d", off, off+int64(len(dest))-1)
	res, err := f.root.request(ctx, f.id+"/original", "bytes="+span)
	if err != nil {
		return nil, syscall.EIO
	}
	defer res.Body.Close()
	if res.StatusCode != 206 || res.Header.Get("Content-Range") != fmt.Sprintf("bytes %s/%d", span, f.attr.Size) {
		return nil, syscall.EIO
	}
	if _, err = io.ReadFull(res.Body, dest); err != nil {
		return nil, syscall.EIO
	}
	return fuse.ReadResultData(dest), 0
}

func (f *media) Open(_ context.Context, flags uint32) (fs.FileHandle, uint32, syscall.Errno) {
	if flags&syscall.O_ACCMODE != syscall.O_RDONLY {
		return nil, 0, syscall.EROFS
	}
	return nil, 0, 0
}
