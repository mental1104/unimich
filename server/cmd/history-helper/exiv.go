package main

import (
	"bytes"
	"context"
	"os/exec"
	"strings"
	"time"

	"github.com/mental1104/immich/server/internal/application"
)

const dateKey = "Exif.Photo.DateTimeOriginal"
const offsetKey = "Exif.Photo.OffsetTimeOriginal"

// 仅接受唯一、定长的原始 EXIF 值，不用 XMP、文件时间或显示格式补全日期。
func exivFields(raw []byte, wantOffset bool) (string, string, bool) {
	var date, offset string
	for _, line := range strings.Split(strings.TrimSuffix(string(raw), "\n"), "\n") {
		f := strings.Fields(line)
		if len(f) < 4 || f[1] != "Ascii" {
			return "", "", false
		}
		switch f[0] {
		case dateKey:
			if date != "" || len(f) != 5 || f[2] != "20" {
				return "", "", false
			}
			date = f[3] + " " + f[4]
			if len(date) != 19 || !application.ValidOriginalDate(date) {
				return "", "", false
			}
		case offsetKey:
			if !wantOffset || offset != "" || len(f) != 4 || f[2] != "7" {
				return "", "", false
			}
			if _, err := time.Parse("-07:00", f[3]); err != nil {
				return "", "", false
			}
			offset = f[3]
		default:
			return "", "", false
		}
	}
	return date, offset, date != "" && (!wantOffset || offset != "")
}

// 仅用于只读核验。完整标签、警告检查、写入与最终发布仍沿用原流程。
func (h *helper) exivDate(ctx context.Context, data []byte, wantOffset bool) (string, string, bool) {
	if h.exiv == "" {
		return "", "", false
	}
	jpeg := bytes.HasPrefix(data, []byte("\xff\xd8\xff")) && bytes.Count(data, []byte("Exif\x00\x00")) == 1
	png := bytes.HasPrefix(data, []byte("\x89PNG\r\n\x1a\n")) && bytes.Count(data, []byte("eXIf")) == 1
	if !jpeg && !png {
		return "", "", false
	}
	child, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	args := []string{"-K", dateKey}
	if wantOffset {
		args = append(args, "-K", offsetKey)
	}
	cmd := exec.CommandContext(child, h.exiv, append(args, "-Pkycv", "-")...)
	cmd.Dir = h.root
	cmd.Stdin = bytes.NewReader(data)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err == nil && stderr.Len() == 0 && len(out) < 512 {
		return exivFields(out, wantOffset)
	}
	return "", "", false
}
