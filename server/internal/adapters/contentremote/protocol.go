// Package contentremote 通过受信SSH传输原片字节和指纹证据，不传输路径、账号或数据库凭据。
package contentremote

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"

	"github.com/mental1104/immich/server/internal/domain"
)

const protocolMagic = "UMICFP01"
const maxRecovery = 64 * 1024 * 1024
const maxResult = 64 * 1024

// Result 是一次完整计算的回执；Failure非空不提供成功证据，恢复配方不回传NAS。
type Result struct {
	Evidence domain.ContentEvidence
	Failure  string
}

// writeRequest 将size个原片字节及可选recovery写入w；短读或写失败终止会话，不能提交部分文件。
// source由调用方打开并负责关闭；本函数不加载完整视频或RAW。
func writeRequest(w io.Writer, source io.Reader, size int64, recovery []byte) error {
	if size <= 0 || len(recovery) > maxRecovery {
		return errors.New("Invalid remote content frame")
	}
	var header [24]byte
	copy(header[:8], protocolMagic)
	binary.BigEndian.PutUint64(header[8:16], uint64(size))
	binary.BigEndian.PutUint64(header[16:24], uint64(len(recovery)))
	if _, err := w.Write(header[:]); err != nil {
		return err
	}
	if _, err := w.Write(recovery); err != nil {
		return err
	}
	_, err := io.CopyN(w, source, size)
	return err
}

// readResult 从r接收有界JSON回执，防止异常远端返回无界数据；错误不得当成文件解析失败。
func readResult(r io.Reader) (Result, error) {
	var result Result
	var header [4]byte
	if _, err := io.ReadFull(r, header[:]); err != nil {
		return result, err
	}
	size := binary.BigEndian.Uint32(header[:])
	if size == 0 || size > maxResult {
		return result, errors.New("Invalid remote result frame")
	}
	data := make([]byte, size)
	if _, err := io.ReadFull(r, data); err != nil {
		return result, err
	}
	err := json.Unmarshal(data, &result)
	return result, err
}

// writeResult 将result编码至w，长度超限或输出故障时停止连接，返回值为传输错误。
func writeResult(w io.Writer, result Result) error {
	data, err := json.Marshal(result)
	if err != nil || len(data) > maxResult {
		return errors.New("Invalid remote result")
	}
	var header [4]byte
	binary.BigEndian.PutUint32(header[:], uint32(len(data)))
	if _, err = w.Write(header[:]); err == nil {
		_, err = w.Write(data)
	}
	return err
}
