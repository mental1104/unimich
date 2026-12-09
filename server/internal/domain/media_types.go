package domain

import (
	"path/filepath"
	"strings"
)

// MediaType 返回 extension 对应的既有 IMAGE/VIDEO；空字符串表示 owning source 不支持。
// 格式集合来自 server/src/utils/mime-types.ts，不依赖上传者声明的 Content-Type。
func MediaType(extension string) string {
	switch strings.ToLower(extension) {
	case ".3fr", ".ari", ".arw", ".cap", ".cin", ".cr2", ".cr3", ".crw", ".dcr", ".dng", ".erf", ".fff", ".iiq", ".k25", ".kdc", ".mrw", ".nef", ".nrw", ".orf", ".ori", ".pef", ".psd", ".raf", ".raw", ".rw2", ".rwl", ".sr2", ".srf", ".srw", ".x3f", ".avif", ".bmp", ".gif", ".jfif", ".jpeg", ".jpg", ".png", ".webp", ".heic", ".heif", ".hif", ".insp", ".jp2", ".jpe", ".jxl", ".mpo", ".svg", ".tif", ".tiff":
		return "IMAGE"
	case ".3gp", ".3gpp", ".avi", ".flv", ".insv", ".m2t", ".m2ts", ".m4v", ".mkv", ".mov", ".mp4", ".mpe", ".mpeg", ".mpg", ".mts", ".mxf", ".ts", ".vob", ".webm", ".wmv":
		return "VIDEO"
	default:
		return ""
	}
}

// MediaMIME 根据 name 的后缀返回原服务的 MIME，不信任请求传来的 MIME。
func MediaMIME(name string) string {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".3fr":
		return "image/3fr"
	case ".ari":
		return "image/ari"
	case ".arw":
		return "image/arw"
	case ".cap":
		return "image/cap"
	case ".cin":
		return "image/cin"
	case ".cr2":
		return "image/cr2"
	case ".cr3":
		return "image/cr3"
	case ".crw":
		return "image/crw"
	case ".dcr":
		return "image/dcr"
	case ".dng":
		return "image/dng"
	case ".erf":
		return "image/erf"
	case ".fff":
		return "image/fff"
	case ".iiq":
		return "image/iiq"
	case ".k25":
		return "image/k25"
	case ".kdc":
		return "image/kdc"
	case ".mrw":
		return "image/mrw"
	case ".nef":
		return "image/nef"
	case ".nrw":
		return "image/nrw"
	case ".orf":
		return "image/orf"
	case ".ori":
		return "image/ori"
	case ".pef":
		return "image/pef"
	case ".psd":
		return "image/psd"
	case ".raf":
		return "image/raf"
	case ".raw":
		return "image/raw"
	case ".rw2":
		return "image/rw2"
	case ".rwl":
		return "image/rwl"
	case ".sr2":
		return "image/sr2"
	case ".srf":
		return "image/srf"
	case ".srw":
		return "image/srw"
	case ".x3f":
		return "image/x3f"
	case ".avif":
		return "image/avif"
	case ".bmp":
		return "image/bmp"
	case ".gif":
		return "image/gif"
	case ".jfif":
		return "image/jpeg"
	case ".jpeg":
		return "image/jpeg"
	case ".jpg":
		return "image/jpeg"
	case ".png":
		return "image/png"
	case ".webp":
		return "image/webp"
	case ".heic":
		return "image/heic"
	case ".heif":
		return "image/heif"
	case ".hif":
		return "image/heif"
	case ".insp":
		return "image/jpeg"
	case ".jp2":
		return "image/jp2"
	case ".jpe":
		return "image/jpeg"
	case ".jxl":
		return "image/jxl"
	case ".mpo":
		return "image/jpeg"
	case ".svg":
		return "image/svg+xml"
	case ".tif":
		return "image/tiff"
	case ".tiff":
		return "image/tiff"
	case ".3gp":
		return "video/3gpp"
	case ".3gpp":
		return "video/3gpp"
	case ".avi":
		return "video/avi"
	case ".flv":
		return "video/x-flv"
	case ".insv":
		return "video/mp4"
	case ".m2t":
		return "video/mp2t"
	case ".m2ts":
		return "video/mp2t"
	case ".m4v":
		return "video/x-m4v"
	case ".mkv":
		return "video/x-matroska"
	case ".mov":
		return "video/quicktime"
	case ".mp4":
		return "video/mp4"
	case ".mpe":
		return "video/mpeg"
	case ".mpeg":
		return "video/mpeg"
	case ".mpg":
		return "video/mpeg"
	case ".mts":
		return "video/mp2t"
	case ".mxf":
		return "application/mxf"
	case ".ts":
		return "video/mp2t"
	case ".vob":
		return "video/mpeg"
	case ".webm":
		return "video/webm"
	case ".wmv":
		return "video/x-ms-wmv"
	case ".xmp":
		return "application/xml"
	default:
		return "application/octet-stream"
	}
}

// WebImage 判断 path 是否属于原服务可直接显示的图片格式，用于 fullsize 重定向。
func WebImage(path string) bool {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".avif", ".bmp", ".gif", ".jfif", ".jpeg", ".jpg", ".png", ".webp":
		return true
	default:
		return false
	}
}
