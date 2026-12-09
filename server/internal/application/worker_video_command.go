package application

import (
	"errors"
	"fmt"
	"github.com/mental1104/immich/server/internal/ports"
	"math"
	"strconv"
	"strings"
)

// workerVideoBuilder 复现原离线BaseConfig派生关系的完整策略投影；原调用不传HLS tuning，因此没有strictGop/lowLatency。
type workerVideoBuilder struct {
	policy     ports.WorkerVideoPolicy
	interfaces ports.WorkerVideoInterfaces
	device     string
}

// workerVideoInteger 保留JS parseInt的前缀、符号和十六进制语义；无有效前缀返回NaN，不擅自接受小数后半段。
func workerVideoInteger(text string) float64 {
	text = strings.TrimLeftFunc(text, func(r rune) bool {
		return r == '\ufeff' || strings.ContainsRune(" \t\r\n\v\f\u00a0\u2028\u2029\u1680\u2000\u2001\u2002\u2003\u2004\u2005\u2006\u2007\u2008\u2009\u200a\u202f\u205f\u3000", r)
	})
	sign := 1.0
	if strings.HasPrefix(text, "+") {
		text = text[1:]
	} else if strings.HasPrefix(text, "-") {
		sign = -1
		text = text[1:]
	}
	base := 10.0
	if strings.HasPrefix(text, "0x") || strings.HasPrefix(text, "0X") {
		base = 16
		text = text[2:]
	}
	count := 0
	for _, r := range text {
		digit := -1
		if r >= '0' && r <= '9' {
			digit = int(r - '0')
		} else if r >= 'a' && r <= 'f' {
			digit = int(r-'a') + 10
		} else if r >= 'A' && r <= 'F' {
			digit = int(r-'A') + 10
		}
		if digit < 0 || float64(digit) >= base {
			break
		}
		count++
	}
	if count == 0 {
		return math.NaN()
	}
	prefix := text[:count]
	if base == 16 {
		prefix = "0x" + prefix + "p0"
	}
	value, err := strconv.ParseFloat(prefix, 64)
	if err != nil && !math.IsInf(value, 0) {
		return math.NaN()
	}
	return sign * value
}

// workerVideoNumber 输出原String(number)使用的有限十进制值，NaN/Infinity保留JS拼写供原错误边界处理。
func workerVideoNumber(value float64) string {
	if math.IsNaN(value) {
		return "NaN"
	}
	if math.IsInf(value, 1) {
		return "Infinity"
	}
	if math.IsInf(value, -1) {
		return "-Infinity"
	}
	if value == 0 {
		return "0"
	}
	if math.Abs(value) >= 1e21 || math.Abs(value) < 1e-6 {
		text := strconv.FormatFloat(value, 'e', -1, 64)
		parts := strings.Split(text, "e")
		exponent, _ := strconv.Atoi(parts[1])
		sign := ""
		if exponent >= 0 {
			sign = "+"
		}
		return parts[0] + "e" + sign + strconv.Itoa(exponent)
	}
	return strconv.FormatFloat(value, 'f', -1, 64)
}

// workerVideoCodecSupport 固定源SUPPORTED_HWA_CODECS的顺序，用于原错误消息和硬件策略校验。
func workerVideoCodecSupport(accel string) []string {
	switch accel {
	case "disabled", "qsv", "vaapi":
		return []string{"h264", "hevc", "vp9", "av1"}
	case "nvenc":
		return []string{"h264", "hevc", "av1"}
	case "rkmpp":
		return []string{"h264", "hevc"}
	}
	return nil
}

// workerVideoContains 使用原Array.includes精确字符串匹配，不把大小写不同的codec视为同一个名称。
func workerVideoContains(values []string, value string) bool {
	for _, candidate := range values {
		if candidate == value {
			return true
		}
	}
	return false
}

// newWorkerVideoBuilder 校验原codec/硬件选择并固定启动探测设备；无设备错误在原try/catch之前传播。
func newWorkerVideoBuilder(policy ports.WorkerVideoPolicy, interfaces ports.WorkerVideoInterfaces) (workerVideoBuilder, error) {
	b := workerVideoBuilder{policy: policy, interfaces: interfaces}
	if policy.Accel == "disabled" {
		if !workerVideoContains(workerVideoCodecSupport("disabled"), policy.TargetVideoCodec) {
			return b, fmt.Errorf("Codec '%s' is unsupported", policy.TargetVideoCodec)
		}
		return b, nil
	}
	supported := workerVideoCodecSupport(policy.Accel)
	if supported == nil {
		return b, fmt.Errorf("%s acceleration is unsupported", strings.ToUpper(policy.Accel))
	}
	if !workerVideoContains(supported, policy.TargetVideoCodec) {
		return b, fmt.Errorf("%s acceleration does not support codec '%s'. Supported codecs: %s", strings.ToUpper(policy.Accel), strings.ToUpper(policy.TargetVideoCodec), strings.Join(supported, ","))
	}
	if policy.Accel == "nvenc" {
		b.device = "0"
		return b, nil
	}
	if policy.PreferredHWDevice == "auto" {
		if len(interfaces.DRI) == 0 {
			return b, errors.New("No /dev/dri devices found. If using Docker, make sure at least one /dev/dri device is mounted")
		}
		device := ""
		for _, candidate := range interfaces.DRI {
			if (strings.HasPrefix(candidate, "renderD") || strings.HasPrefix(candidate, "card")) && (device == "" || candidate > device) {
				device = candidate
			}
		}
		if device == "" {
			return b, errors.New("Reduce of empty array with no initial value")
		}
		b.device = "/dev/dri/" + device
	} else {
		device := strings.Replace(policy.PreferredHWDevice, "/dev/dri/", "", 1)
		if !workerVideoContains(interfaces.DRI, device) {
			return b, fmt.Errorf("Device '%s' does not exist. If using Docker, make sure this device is mounted", device)
		}
		b.device = "/dev/dri/" + device
	}
	return b, nil
}

// BuildWorkerVideoCommand 只生成原离线getCommand参数，不启用队列、连接硬件或扩展HLS入口。
func BuildWorkerVideoCommand(policy ports.WorkerVideoPolicy, interfaces ports.WorkerVideoInterfaces, target ports.WorkerVideoTarget, video ports.WorkerVideoStream, audio *ports.WorkerVideoAudio) (ports.WorkerVideoCommand, error) {
	b, err := newWorkerVideoBuilder(policy, interfaces)
	if err != nil {
		return ports.WorkerVideoCommand{}, err
	}
	output := b.output(target, video, audio)
	preset, err := b.preset()
	if err != nil {
		return ports.WorkerVideoCommand{}, err
	}
	output = append(output, preset...)
	output = append(output, b.bitrate()...)
	output = append(output, b.encoder()...)
	output = append(output, "-movflags", "faststart", "-fps_mode", "passthrough", "-v", "verbose")
	if target == ports.WorkerVideoAll || target == ports.WorkerVideoVideoTarget {
		filters := b.filters(video)
		if len(filters) > 0 {
			output = append(output, "-vf", strings.Join(filters, ","))
		}
	}
	return ports.WorkerVideoCommand{InputOptions: b.input(), OutputOptions: output, TwoPass: b.twoPass()}, nil
}

// input 保留四种硬件的软件/硬件解码入口和noautorotate；软件编码原输入线程选项为空。
func (b workerVideoBuilder) input() []string {
	p := b.policy
	switch p.Accel {
	case "nvenc":
		if p.AccelDecode {
			return []string{"-hwaccel", "cuda", "-hwaccel_output_format", "cuda", "-noautorotate", "-threads", "1"}
		}
		return []string{"-init_hw_device", "cuda=cuda:" + b.device, "-filter_hw_device", "cuda"}
	case "qsv":
		if p.AccelDecode {
			return []string{"-hwaccel", "qsv", "-hwaccel_output_format", "qsv", "-async_depth", "4", "-noautorotate", "-qsv_device", b.device, "-threads", "1"}
		}
		return []string{"-init_hw_device", "qsv=hw,child_device=" + b.device, "-filter_hw_device", "hw"}
	case "vaapi":
		if p.AccelDecode {
			return []string{"-hwaccel", "vaapi", "-hwaccel_output_format", "vaapi", "-noautorotate", "-hwaccel_device", b.device, "-threads", "1"}
		}
		return []string{"-init_hw_device", "vaapi=accel:" + b.device, "-filter_hw_device", "accel"}
	case "rkmpp":
		if p.AccelDecode {
			return []string{"-hwaccel", "rkmpp", "-hwaccel_output_format", "drm_prime", "-afbc", "rga", "-noautorotate"}
		}
	}
	return []string{}
}

// bframes 保留QSV的原默认7；其他离线类直接沿用配置值。
func (b workerVideoBuilder) bframes() int {
	if b.policy.Accel == "qsv" && b.policy.BFrames < 0 {
		return 7
	}
	return b.policy.BFrames
}

// refs 保留NVENC短B链限制和QSV默认5，不能替换为统一参考帧数量。
func (b workerVideoBuilder) refs() int {
	p := b.policy
	if p.Accel == "nvenc" && b.bframes() > 0 && b.bframes() < 3 && p.Refs < 3 {
		return 0
	}
	if p.Accel == "qsv" && p.Refs <= 0 {
		return 5
	}
	return p.Refs
}

// videoCodec 将软件AV1固定映射libsvtav1，其他硬件按原codec_accel构造名称。
func (b workerVideoBuilder) videoCodec() string {
	p := b.policy
	if p.Accel != "disabled" {
		return p.TargetVideoCodec + "_" + p.Accel
	}
	if p.TargetVideoCodec == "av1" {
		return "libsvtav1"
	}
	return p.TargetVideoCodec
}

// output 保留编码/复制选择、音频索引、双声道、B帧/参考帧/GOP和hvc1标记的原顺序。
func (b workerVideoBuilder) output(target ports.WorkerVideoTarget, video ports.WorkerVideoStream, audio *ports.WorkerVideoAudio) []string {
	p := b.policy
	videoCodec, audioCodec := "copy", "copy"
	if target == ports.WorkerVideoAll || target == ports.WorkerVideoVideoTarget {
		videoCodec = b.videoCodec()
	}
	if target == ports.WorkerVideoAll || target == ports.WorkerVideoAudioTarget {
		audioCodec = map[string]string{"aac": "aac", "mp3": "mp3", "opus": "libopus", "pcm_s16le": "pcm_s16le"}[p.TargetAudioCodec]
	}
	options := []string{}
	if p.Accel == "nvenc" {
		options = append(options, "-tune", "hq", "-qmin", "0", "-rc-lookahead", "20", "-i_qfactor", "0.75")
	}
	options = append(options, "-c:v", videoCodec, "-c:a", audioCodec, "-map", "0:"+strconv.Itoa(video.Index), "-map_metadata", "-1")
	if audio != nil {
		options = append(options, "-map", "0:"+strconv.Itoa(audio.Index))
		if target == ports.WorkerVideoAll || target == ports.WorkerVideoAudioTarget {
			options = append(options, "-ac", "2")
		}
	}
	if frames := b.bframes(); frames > -1 {
		options = append(options, "-bf", strconv.Itoa(frames))
	}
	if refs := b.refs(); refs > 0 {
		options = append(options, "-refs", strconv.Itoa(refs))
	}
	gop := p.GOPSize
	if p.Accel != "disabled" && gop <= 0 {
		gop = 256
	}
	if gop > 0 {
		options = append(options, "-g", strconv.Itoa(gop))
	}
	if p.TargetVideoCodec == "hevc" && (videoCodec != "copy" || video.CodecName == "hevc") {
		options = append(options, "-tag:v", "hvc1")
	}
	if p.Accel == "nvenc" {
		if b.bframes() > 0 {
			options = append(options, "-b_ref_mode", "middle", "-b_qfactor", "1.1")
		}
		if p.TemporalAQ {
			options = append(options, "-temporal-aq", "1")
		}
	}
	if p.Accel == "qsv" && p.TargetVideoCodec == "vp9" {
		options = append(options, "-low_power", "1")
	}
	return options
}

// preset 保留各编码器不同速度映射，RKMPP按codec固定level，不把无效preset改成默认值。
func (b workerVideoBuilder) preset() ([]string, error) {
	presets := []string{"veryslow", "slower", "slow", "medium", "fast", "faster", "veryfast", "superfast", "ultrafast"}
	index := -1
	for i, preset := range presets {
		if preset == b.policy.Preset {
			index = i
			break
		}
	}
	switch b.policy.Accel {
	case "nvenc":
		if index < 0 {
			return []string{}, nil
		}
		return []string{"-preset", "p" + strconv.Itoa(7-min(6, index))}, nil
	case "qsv", "vaapi":
		if index < 0 {
			return []string{}, nil
		}
		key := "-preset"
		if b.policy.Accel == "vaapi" {
			key = "-compression_level"
		}
		return []string{key, strconv.Itoa(min(6, index) + 1)}, nil
	case "rkmpp":
		switch b.policy.TargetVideoCodec {
		case "h264":
			return []string{"-level", "51"}, nil
		case "hevc":
			return []string{"-level", "153"}, nil
		}
		return nil, fmt.Errorf("Incompatible video codec for RKMPP: %s", b.policy.TargetVideoCodec)
	}
	switch b.policy.TargetVideoCodec {
	case "vp9":
		speed := min(index, 5)
		if speed < 0 {
			return []string{}, nil
		}
		return []string{"-cpu-used", strconv.Itoa(speed)}, nil
	case "av1":
		return []string{"-preset", strconv.Itoa(index + 4)}, nil
	}
	return []string{"-preset", b.policy.Preset}, nil
}

// maximum 将原parseInt||0归一为0，保留负数和单位切片行为，而不是替换成新的bitrate语法。
func (b workerVideoBuilder) maximum() float64 {
	value := workerVideoInteger(b.policy.MaxBitrate)
	if math.IsNaN(value) {
		return 0
	}
	return value
}

// unit 按原trim后数值字符串长度切片，空单位才使用k，原非规范输入仍交ffmpeg报告错误。
func (b workerVideoBuilder) unit() string {
	text := strings.Trim(strings.TrimSpace(b.policy.MaxBitrate), "\ufeff")
	text = strings.TrimSpace(text)
	count := len(workerVideoNumber(b.maximum()))
	if count >= len(text) {
		return "k"
	}
	return text[count:]
}

// twoPass 保留VP9/AV1与基类的差异：它们即使无maxBitrate也按原twoPass执行。
func (b workerVideoBuilder) twoPass() bool {
	p := b.policy
	if p.Accel != "disabled" {
		return false
	}
	if p.TargetVideoCodec == "vp9" || p.TargetVideoCodec == "av1" {
		return p.TwoPass
	}
	return p.TwoPass && b.maximum() > 0
}

// cqp 保留QSV和VAAPI对VP9及auto/ICQ的不同解释。
func (b workerVideoBuilder) cqp() bool {
	p := b.policy
	switch p.Accel {
	case "qsv":
		return p.CQMode == "cqp" || p.TargetVideoCodec == "vp9"
	case "vaapi":
		return p.CQMode != "icq" || p.TargetVideoCodec == "vp9"
	}
	return p.CQMode == "cqp"
}

// bitrate 保留原各类CRF/QP、峰值/目标/最小码率与multipass顺序；浮点min保留例如345.5k。
func (b workerVideoBuilder) bitrate() []string {
	p := b.policy
	maximum := b.maximum()
	target := math.Ceil(maximum / 1.45)
	minimum := target / 2
	unit := b.unit()
	maxText, targetText, minText := workerVideoNumber(maximum)+unit, workerVideoNumber(target)+unit, workerVideoNumber(minimum)+unit
	crf := strconv.Itoa(p.CRF)
	switch p.Accel {
	case "nvenc":
		if maximum > 0 && p.TwoPass {
			return []string{"-b:v", targetText, "-maxrate", maxText, "-bufsize", targetText, "-multipass", "2"}
		}
		if maximum > 0 {
			return []string{"-cq:v", crf, "-maxrate", maxText, "-bufsize", targetText}
		}
		return []string{"-cq:v", crf}
	case "qsv":
		key := "-global_quality:v"
		if b.cqp() {
			key = "-q:v"
		}
		options := []string{key, crf}
		if maximum > 0 {
			if !b.cqp() {
				options = append(options, "-b:v", targetText)
			}
			options = append(options, "-maxrate", maxText, "-bufsize", workerVideoNumber(maximum*2)+unit)
		}
		return options
	case "vaapi":
		options := []string{}
		if p.TargetVideoCodec == "vp9" {
			options = append(options, "-bsf:v", "vp9_raw_reorder,vp9_superframe")
		}
		if maximum > 0 {
			return append(options, "-b:v", targetText, "-maxrate", maxText, "-minrate", minText, "-rc_mode", "3")
		}
		if b.cqp() {
			return append(options, "-qp:v", crf, "-global_quality:v", crf, "-rc_mode", "1")
		}
		return append(options, "-global_quality:v", crf, "-rc_mode", "4")
	case "rkmpp":
		if maximum > 0 {
			return []string{"-rc_mode", "AVBR", "-b:v", maxText}
		}
		return []string{"-rc_mode", "CQP", "-qp_init", crf}
	}
	key := "-crf"
	if b.cqp() {
		key = "-q:v"
	}
	if p.TargetVideoCodec == "av1" {
		return []string{"-crf", crf}
	}
	if p.TargetVideoCodec == "vp9" {
		if maximum > 0 && b.twoPass() {
			return []string{"-b:v", targetText, "-minrate", minText, "-maxrate", maxText}
		}
		return []string{key, crf, "-b:v", maxText}
	}
	if b.twoPass() {
		return []string{"-b:v", targetText, "-minrate", minText, "-maxrate", maxText}
	}
	if maximum > 0 {
		return []string{key, crf, "-maxrate", maxText, "-bufsize", workerVideoNumber(maximum*2) + unit}
	}
	return []string{key, crf}
}

// encoder 保留软件线程、libsvtav1参数及NVENC硬解码忽略输出threads的原差异。
func (b workerVideoBuilder) encoder() []string {
	p := b.policy
	threads := []string{}
	if p.Threads > 0 {
		threads = []string{"-threads", strconv.Itoa(p.Threads)}
	}
	if p.Accel == "nvenc" && p.AccelDecode {
		return []string{}
	}
	if p.Accel == "rkmpp" {
		return []string{}
	}
	if p.Accel != "disabled" {
		return threads
	}
	switch p.TargetVideoCodec {
	case "h264":
		if p.Threads == 1 {
			threads = append(threads, "-x264-params", "frame-threads=1:pools=none")
		}
		return threads
	case "hevc":
		if p.Threads == 1 {
			threads = append(threads, "-x265-params", "frame-threads=1:pools=none")
		}
		return threads
	case "vp9":
		return append([]string{"-row-mt", "1"}, threads...)
	case "av1":
		params := []string{}
		if p.Threads > 0 {
			params = append(params, "lp="+strconv.Itoa(p.Threads))
		}
		if b.maximum() > 0 {
			params = append(params, "mbr="+workerVideoNumber(b.maximum())+b.unit())
		}
		if len(params) > 0 {
			return []string{"-svtav1-params", strings.Join(params, ":")}
		}
	}
	return []string{}
}

// targetResolution 保留original和奇数减一，不擅自保证新尺寸为正。
func (b workerVideoBuilder) targetResolution(video ports.WorkerVideoStream) float64 {
	target := workerVideoInteger(b.policy.TargetResolution)
	if b.policy.TargetResolution == "original" {
		target = float64(min(video.Width, video.Height))
	}
	if math.Mod(target, 2) != 0 {
		target--
	}
	return target
}

// shouldScale 沿原短边阈值/奇数尺寸判断，不把分辨率策略与target视频方向混为一体。
func (b workerVideoBuilder) shouldScale(video ports.WorkerVideoStream) bool {
	return video.Width%2 != 0 || video.Height%2 != 0 || float64(min(video.Width, video.Height)) > b.targetResolution(video)
}

// scale 硬解码原noautorotate后使用存储方向；QSV缩放mult=1，其他类为2。
func (b workerVideoBuilder) scale(video ports.WorkerVideoStream) string {
	vertical := video.Height > video.Width
	if b.policy.Accel == "disabled" || !b.policy.AccelDecode {
		vertical = vertical != (video.Rotation == 90 || video.Rotation == -90)
	}
	mult := "2"
	if b.policy.Accel == "qsv" {
		mult = "1"
	}
	target := workerVideoNumber(b.targetResolution(video))
	if vertical {
		return target + ":-" + mult
	}
	return "-" + mult + ":" + target
}

// shouldTonemap 只对原两种HDR转移函数启用，disabled不添加颜色转换滤镜。
func (b workerVideoBuilder) shouldTonemap(video ports.WorkerVideoStream) bool {
	return b.policy.Tonemap != "disabled" && (video.ColorTransfer == 16 || video.ColorTransfer == 18)
}

// tone 沿原CPU/CUDA/OpenCL链路生成固定BT709/PC色彩设置，真实硬件能力由执行器决定。
func (b workerVideoBuilder) tone(video ports.WorkerVideoStream) []string {
	if !b.shouldTonemap(video) {
		return []string{}
	}
	p := b.policy
	if p.Accel == "nvenc" && p.AccelDecode {
		return []string{"tonemap_cuda=desat=0:matrix=bt709:primaries=bt709:range=pc:tonemap=" + p.Tonemap + ":tonemap_mode=lum:transfer=bt709:peak=100"}
	}
	if (p.Accel == "qsv" || p.Accel == "vaapi") && p.AccelDecode {
		return []string{"hwmap=derive_device=opencl", "tonemap_opencl=desat=0:format=nv12:matrix=bt709:primaries=bt709:transfer=bt709:range=pc:tonemap=" + p.Tonemap + ":tonemap_mode=lum:peak=100", "hwmap=derive_device=" + p.Accel + ":reverse=1,format=" + p.Accel}
	}
	return []string{"tonemapx=tonemap=" + p.Tonemap + ":desat=0:p=bt709:t=bt709:m=bt709:r=pc:peak=100:format=yuv420p"}
}

// filters 保留软件与四种硬件解码/上传/缩放/tonemap的原顺序，不把软件回退提前合并到命令。
func (b workerVideoBuilder) filters(video ports.WorkerVideoStream) []string {
	p := b.policy
	tones := b.tone(video)
	scale := b.scale(video)
	shouldScale := b.shouldScale(video)
	not420 := !strings.HasSuffix(video.PixelFormat, "420p")
	if p.Accel == "disabled" || p.Accel == "rkmpp" && !p.AccelDecode {
		options := []string{}
		if shouldScale {
			options = append(options, "scale="+scale)
		}
		if len(tones) > 0 {
			options = append(options, tones...)
		} else if not420 {
			options = append(options, "format=yuv420p")
		}
		return options
	}
	if p.Accel == "nvenc" {
		if !p.AccelDecode {
			options := append(tones, "hwupload_cuda")
			if shouldScale {
				options = append(options, "scale_cuda="+scale+":format=nv12")
			}
			return options
		}
		options := []string{}
		if shouldScale || len(tones) == 0 && not420 {
			options = append(options, "scale_cuda="+scale)
		}
		options = append(options, tones...)
		if len(options) > 0 {
			options[len(options)-1] += ":format=nv12"
		}
		return options
	}
	if p.Accel == "qsv" || p.Accel == "vaapi" {
		if !p.AccelDecode {
			options := append(tones, "hwupload=extra_hw_frames=64")
			if shouldScale {
				options = append(options, "scale_"+p.Accel+"="+scale+":mode=hq:format=nv12")
			}
			return options
		}
		suffix := ":mode=hq"
		if p.Accel == "qsv" {
			suffix = ":async_depth=4:mode=hq"
		}
		options := []string{}
		if len(tones) == 0 && not420 {
			options = append(options, "scale_"+p.Accel+"="+scale+suffix+":format=nv12")
		} else if shouldScale {
			options = append(options, "scale_"+p.Accel+"="+scale+suffix)
		}
		return append(options, tones...)
	}
	if p.Accel == "rkmpp" && p.AccelDecode {
		if b.shouldTonemap(video) {
			options := []string{"scale_rkrga=" + scale + ":format=p010:afbc=1:async_depth=4"}
			if b.interfaces.Mali {
				return append(options, "hwmap=derive_device=opencl:mode=read", "tonemap_opencl=format=nv12:r=pc:p=bt709:t=bt709:m=bt709:tonemap="+p.Tonemap+":desat=0:tonemap_mode=lum:peak=100", "hwmap=derive_device=rkmpp:mode=write:reverse=1", "format=drm_prime")
			}
			return append(options, "hwdownload", "format=p010", tones[0], "hwupload")
		}
		if shouldScale {
			return []string{"scale_rkrga=" + scale + ":format=nv12:afbc=1:async_depth=4"}
		}
	}
	return []string{}
}
