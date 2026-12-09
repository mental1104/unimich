package storage

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"

	"github.com/mental1104/immich/server/internal/ports"
)

// WorkerIphoneReferenceImageFiles 只读本轮已验证归属的图像文件，不创建快照、写标签或建立引用。
type WorkerIphoneReferenceImageFiles struct{}

// LstatWorkerIphoneReferenceImage 在ctx下保留原inode/纳秒身份，不跟随最终符号链接。
func (WorkerIphoneReferenceImageFiles) LstatWorkerIphoneReferenceImage(ctx context.Context, path string) (ports.WorkerIphoneReferenceStat, error) {
	if err := ctx.Err(); err != nil {
		return ports.WorkerIphoneReferenceStat{}, err
	}
	info, err := os.Lstat(path)
	if err != nil {
		return ports.WorkerIphoneReferenceStat{}, err
	}
	signature, err := backupSignature(info)
	return ports.WorkerIphoneReferenceStat{Signature: signature, Size: info.Size(), Regular: info.Mode().IsRegular()}, err
}

// RealpathWorkerIphoneReferenceImage 返回原realpath的绝对规范路径，供调用方与未改写的输入逐字比较。
func (WorkerIphoneReferenceImageFiles) RealpathWorkerIphoneReferenceImage(ctx context.Context, path string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	actual, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", err
	}
	return filepath.Abs(actual)
}

// ReadWorkerIphoneReferenceFile 在ctx下有界读取最多64MiB；读取期间增长也不能造成无界内存分配。
func (WorkerIphoneReferenceImageFiles) ReadWorkerIphoneReferenceFile(ctx context.Context, path string) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, 64*1024*1024+1))
	if err != nil {
		return nil, err
	}
	if len(data) > 64*1024*1024 {
		return nil, errors.New("Unsafe backup reference file")
	}
	if err = ctx.Err(); err != nil {
		return nil, err
	}
	return data, nil
}

// ReadWorkerIphoneReferenceHeader 沿原读取八字节并以零补齐短文件，不为格式分类重复读取64MiB正文。
func(WorkerIphoneReferenceImageFiles)ReadWorkerIphoneReferenceHeader(ctx context.Context,path string)([]byte,error){if err:=ctx.Err();err!=nil{return nil,err};file,err:=os.Open(path);if err!=nil{return nil,err};defer file.Close();header:=make([]byte,8);_,err=file.ReadAt(header,0);if errors.Is(err,io.EOF){err=nil};return header,err}
