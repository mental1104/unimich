package panorama

import (
	"path/filepath"
	"strconv"
	"strings"

	"github.com/mental1104/immich/server/go-api/internal/domain"
)

// Window 是服务器计算的有界渲染批次；Directory仅为本缓存.batch目录，不接受客户端命令或路径。
type Window struct {
	Start, Seconds float64
	Segment        int64
	Directory      string
}

// rendition 保留原三档网络预算；各档均为完整2:1球面，不能以裁剪替换降档。
type rendition struct {
	Name                            string
	Width, Height, Bitrate, Maximum int
}

var renditions = []rendition{{"low", 480, 240, 280000, 330000}, {"medium", 960, 480, 1000000, 1200000}, {"high", 1920, 960, 4000000, 5000000}}

// numericText 使用原JSON/JS数值文本规则生成已验证的服务端参数，拒绝非有限值。
func numericText(value float64) (string, error) {
	raw, e := domain.FutoJSON(value)
	return string(raw), e
}

// StreamArguments 映射原QSV/Vulkan模板拼接及三档HLS参数；device为空使用原默认设备。
// window=nil保留旧整片参数；所有路径来自已授权身份，返回值是exec参数数组而不是shell片段。
func StreamArguments(p domain.PanoramaReference, frames float64, audio bool, window *Window, device string) ([]string, error) {
	dir := directory(p)
	if window != nil {
		dir = window.Directory
	}
	if device == "" {
		device = "/dev/dri/renderD128"
	}
	shader := filepath.Join(dir, ".stitch.glsl")
	graph := "[0:v:0]scale_qsv=1280:1280:format=nv12,hwdownload,format=nv12[f];" + "[0:v:1]scale_qsv=1280:1280:format=nv12,hwdownload,format=nv12[b];" + "[f][b]hstack=inputs=2,libplacebo=w=1920:h=960:custom_shader_path=" + shader + ":" + "colorspace=bt709:color_primaries=bt709:color_trc=bt709:range=tv,format=nv12,split=3[high][m0][l0];" + "[m0]scale=960:480,format=nv12[medium];[l0]scale=480:240,format=nv12[low]"
	args := []string{"-hide_banner", "-loglevel", "error", "-nostdin", "-init_hw_device", "qsv=qs:hw,child_device=" + device, "-init_hw_device", "vulkan=vk:0", "-filter_hw_device", "vk", "-hwaccel", "qsv", "-hwaccel_output_format", "qsv"}
	if window != nil {
		start, e := numericText(window.Start)
		if e != nil {
			return nil, e
		}
		args = append(args, "-ss", start)
	}
	args = append(args, "-noautorotate", "-i", p.Input, "-filter_complex", graph)
	if window != nil {
		seconds, e := numericText(window.Seconds)
		if e != nil {
			return nil, e
		}
		args = append(args, "-t", seconds)
	}
	for _, item := range renditions {
		args = append(args, "-map", "["+item.Name+"]")
		if audio {
			args = append(args, "-map", "0:a:0")
		}
	}
	frameText, e := numericText(frames)
	if e != nil {
		return nil, e
	}
	args = append(args, "-c:v", "h264_qsv", "-preset", "veryfast", "-look_ahead", "0", "-async_depth", "1", "-bf", "0", "-g", frameText)
	for index, item := range renditions {
		n := strconv.Itoa(index)
		args = append(args, "-b:v:"+n, strconv.Itoa(item.Bitrate), "-maxrate:v:"+n, strconv.Itoa(item.Maximum), "-bufsize:v:"+n, strconv.Itoa(item.Maximum*2))
	}
	if audio {
		args = append(args, "-c:a", "aac", "-ac", "2", "-ar", "48000", "-b:a", "48k")
	}
	args = append(args, "-map_metadata", "-1", "-map_chapters", "-1", "-max_interleave_delta", "0", "-f", "hls", "-hls_time", "2", "-hls_list_size", "0", "-hls_playlist_type", "event", "-hls_flags", "independent_segments+temp_file")
	if window != nil {
		args = append(args, "-start_number", strconv.FormatInt(window.Segment, 10))
	}
	maps := make([]string, 0, 3)
	for i, item := range renditions {
		m := "v:" + strconv.Itoa(i)
		if audio {
			m += ",a:" + strconv.Itoa(i)
		}
		maps = append(maps, m+",name:"+item.Name)
	}
	args = append(args, "-hls_segment_filename", filepath.Join(dir, "%v-%06d.ts"), "-master_pl_name", "master.m3u8", "-var_stream_map", strings.Join(maps, " "), filepath.Join(dir, "%v.m3u8"))
	return args, nil
}
