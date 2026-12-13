package history

import (
	"encoding/binary"
	"io"
	"os"
	"time"
)

// 只传输 moov 的开头，跳过 mdat 视频帧。大文件支持 64 位 atom 长度。
const moviePrefix = 4096

func MovieHeader(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, os.ErrInvalid
	}
	var header [16]byte
	var pos int64
	for n := 0; n < 128 && pos <= info.Size()-8; n++ {
		if _, err = f.ReadAt(header[:8], pos); err != nil {
			return nil, err
		}
		size := int64(binary.BigEndian.Uint32(header[:4]))
		start := int64(8)
		if size == 1 {
			if _, err = f.ReadAt(header[8:], pos+8); err != nil {
				return nil, err
			}
			size = int64(binary.BigEndian.Uint64(header[8:]))
			start = 16
		} else if size == 0 {
			size = info.Size() - pos
		}
		if size < start || size > info.Size()-pos {
			return nil, io.ErrUnexpectedEOF
		}
		if string(header[4:8]) == "moov" {
			b := make([]byte, min(size-start, moviePrefix))
			_, err = f.ReadAt(b, pos+start)
			return b, err
		}
		pos += size
	}
	return nil, io.ErrUnexpectedEOF
}

// 只认电影头的创建时间，不用修改时间、文件时间或轨道时长。无法确认时转完整标签读取。
func MovieDate(b []byte) bool {
	if len(b) > moviePrefix {
		return false
	}
	for len(b) >= 8 {
		size := int(binary.BigEndian.Uint32(b))
		if size < 8 || size > len(b) {
			return false
		}
		if string(b[4:8]) == "mvhd" {
			if size < 108 {
				return false
			}
			var seconds uint64
			switch b[8] {
			case 0:
				seconds = uint64(binary.BigEndian.Uint32(b[12:16]))
			case 1:
				if size < 120 {
					return false
				}
				seconds = binary.BigEndian.Uint64(b[12:20])
			default:
				return false
			}
			const epoch = 2082844800
			return seconds > epoch && seconds <= uint64(time.Now().Add(48*time.Hour).Unix()+epoch)
		}
		b = b[size:]
	}
	return false
}
