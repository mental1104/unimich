package application

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
	"math"
	"sort"
	"strings"
	"sync"
	"time"
)

// hlsAPIState 只保存分片推断所需的最近请求，不持有转码进程或媒体副本。
type hlsAPIState struct {
	lastSegment, lastVariant     *int
	originalOwner, originalAsset string
}

// hlsSettings 是原 ffmpeg.realtime 的播放列表配置，未知配置字段不进入调度数据。
type hlsSettings struct {
	Enabled     bool
	VideoCodecs []string
	Resolutions []int
	mobileHD    bool
}

// HLS 组合资源权限、只读元数据、原 worker 回执和文件，数据库租约/转码仍由原 worker 写入。
type HLS struct {
	store     ports.HLSStore
	files     ports.HLSFiles
	worker    ports.HLSWorker
	read      *AssetRead
	info      *ServerInfo
	constants domain.HLSConstants
	mu        sync.Mutex
	sessions  map[string]*hlsAPIState
}

// NewHLS 为 store/files/worker/read/info 装配服务，读取编译嵌入的原常量；不发任务或扫描图库。
func NewHLS(store ports.HLSStore, files ports.HLSFiles, worker ports.HLSWorker, read *AssetRead, info *ServerInfo) (*HLS, error) {
	var data struct{ HLS domain.HLSConstants }
	if e := json.Unmarshal(serverDefaults, &data); e != nil {
		return nil, e
	}
	if len(data.HLS.Variants) == 0 || len(data.HLS.H264) == 0 || len(data.HLS.HEVC) == 0 || len(data.HLS.AV1) == 0 || data.HLS.SegmentDuration <= 0 {
		return nil, errors.New("invalid embedded HLS constants")
	}
	data.HLS.Variants = append(data.HLS.Variants, mobileHEVC[:]...)
	return &HLS{store: store, files: files, worker: worker, read: read, info: info, constants: data.HLS, sessions: map[string]*hlsAPIState{}}, nil
}

// requireView 在 ctx 下核对 actor 对 id 的原资产浏览范围，分享不继承 owner 整库权限。
func (s *HLS) requireView(ctx context.Context, actor domain.Actor, id string) error {
	allowed, e := s.read.allowed(ctx, actor, id)
	if e != nil {
		return e
	}
	if !allowed {
		return fault(domain.Invalid, "Not found or no asset.view access")
	}
	return nil
}

// settings 在 ctx 下从有效配置读取 realtime；不将开关写入固定响应或静默更改配置。
func (s *HLS) settings(ctx context.Context) (hlsSettings, error) {
	config, e := s.info.Configuration(ctx, "admin", false)
	if e != nil {
		return hlsSettings{}, e
	}
	raw, e := json.Marshal(configValue(config, "ffmpeg", "realtime"))
	if e != nil {
		return hlsSettings{}, e
	}
	var result hlsSettings
	e = json.Unmarshal(raw, &result)
	return result, e
}

// Capabilities 在 ctx 下返回原 Fork 能力声明，不创建会话、不打开原片。
func (s *HLS) Capabilities(ctx context.Context) (map[string]any, error) {
	c, e := s.settings(ctx)
	return map[string]any{"version": 1, "realtimeTranscoding": c.Enabled}, e
}

// reusableHLSID 按原 JSON 数组哈希为 actor/id/playbackID 派生确定性 v4 UUID；playbackID 不是凭据。
func reusableHLSID(actor domain.Actor, id, playbackID string) string {
	raw, _ := json.Marshal([]string{"fork-playback-v1", actor.User.ID, id, playbackID})
	hash := sha256.Sum256(raw)
	text := hex.EncodeToString(hash[:])
	return text[:8] + "-" + text[8:12] + "-4" + text[13:16] + "-8" + text[17:20] + "-" + text[20:32]
}

// newHLSSession 生成新的随机 v4 播放会话，不复用业务资产 ID。
func newHLSSession() (string, error) {
	var raw [16]byte
	if _, e := rand.Read(raw[:]); e != nil {
		return "", e
	}
	raw[6] = (raw[6] & 15) | 64
	raw[8] = (raw[8] & 63) | 128
	text := hex.EncodeToString(raw[:])
	return text[:8] + "-" + text[8:12] + "-" + text[12:16] + "-" + text[16:20] + "-" + text[20:], nil
}

// Main 在 ctx 下为 actor/id 请求真实 worker 租约后生成主列表；playbackID 非空表示原 Fork 账号内复用入口。
func (s *HLS) Main(ctx context.Context, actor domain.Actor, id string, preview bool, playbackID string) (string, error) {
	return s.main(ctx, actor, id, preview, playbackID, "", false)
}

// MobilePlaylist 仅用于 Fork 播放会话。画质偏好不提供额外权限，仍由原有会话与资产校验决定访问。
func (s *HLS) MobilePlaylist(ctx context.Context, actor domain.Actor, id, playbackID string) (string, error) {
	return s.main(ctx, actor, id, false, playbackID, "", actor.Session != nil && actor.Key == nil && actor.SharedLink == nil && playbackID != "")
}

// 移动端使用 HEVC 时追加低带宽档，保留原片不足 720p 时的原有清单。
func mobileHLSSettings(settings hlsSettings, asset domain.HLSStream) hlsSettings {
	if min(asset.Width, asset.Height) < 720 {
		return settings
	}
	if containsHLS(settings.VideoCodecs, "hevc") {
		settings.VideoCodecs = []string{"hevc"}
	} else if !containsHLS(settings.VideoCodecs, "h264") {
		return settings
	}
	settings.Resolutions = []int{720, 1080}
	if containsHLS(settings.VideoCodecs, "hevc") {
		settings.Resolutions = append(settings.Resolutions, 480)
	}
	settings.mobileHD = true
	return settings
}

// MainPlayback 保留原 iOS 网络播放 URL：列表相对链接必须从 video/playback 指向 video/stream/。
// ctx/actor/id 仍经过同一权限、配置、真实 worker 租约检查，不回退原片或伪造就绪。
func (s *HLS) MainPlayback(ctx context.Context, actor domain.Actor, id string) (string, error) {
	return s.main(ctx, actor, id, false, "", "stream/", false)
}

// main 复用同一 HLS 主流程；prefix 是可信路由前缀，playbackID 非空时使用原 Fork 的跨路径相对链接。
func (s *HLS) main(ctx context.Context, actor domain.Actor, id string, preview bool, playbackID, prefix string, mobileHD bool) (string, error) {
	if e := s.requireView(ctx, actor, id); e != nil {
		return "", e
	}
	settings, e := s.settings(ctx)
	if e != nil {
		return "", e
	}
	if !settings.Enabled {
		return "", fault(domain.Invalid, "Real-time transcoding is not enabled")
	}
	asset, e := s.store.HLSMetadata(ctx, id, "")
	if errors.Is(e, ports.ErrNotFound) {
		return "", fault(domain.Missing, "Asset metadata is not yet ready for streaming")
	}
	if e != nil {
		return "", e
	}
	if mobileHD {
		settings = mobileHLSSettings(settings, asset)
	}
	sessionID, e := newHLSSession()
	if e != nil {
		return "", e
	}
	if playbackID != "" {
		sessionID = reusableHLSID(actor, id, playbackID)
		prefix = "../../../../assets/" + id + "/video/stream/"
		current, e := s.store.HLSActiveSession(ctx, sessionID)
		if e != nil && !errors.Is(e, ports.ErrNotFound) {
			return "", e
		}
		if e == nil && current.AssetID == id {
			s.track(sessionID, nil)
			return s.mainPlaylist(sessionID, prefix, asset, settings, preview)
		}
	}
	pending := s.worker.ListenHLS("session:"+sessionID, 5*time.Second)
	defer pending.Close()
	if e = s.worker.SendHLS(ctx, "HlsSessionRequest", domain.HLSEvent{SessionID: sessionID, AssetID: id, OwnerID: actor.User.ID, Preview: &preview}); e != nil {
		return "", e
	}
	if e = pending.Wait(ctx); e != nil {
		return "", e
	}
	s.track(sessionID, nil)
	return s.mainPlaylist(sessionID, prefix, asset, settings, preview)
}

// End 在 ctx 下重新校验 actor/id，发送原结束事件；playbackID 非空时先派生账号隔离的租约。
func (s *HLS) End(ctx context.Context, actor domain.Actor, id, sessionID string, reusable bool) error {
	if e := s.requireView(ctx, actor, id); e != nil {
		return e
	}
	if reusable {
		sessionID = reusableHLSID(actor, id, sessionID)
	}
	if e := s.worker.SendHLS(ctx, "HlsSessionEnd", domain.HLSEvent{SessionID: sessionID}); e != nil {
		return e
	}
	s.SessionEnded(sessionID)
	s.worker.RejectHLS(sessionID+":", "Session ended")
	return nil
}

// SessionEnded 清理 id 的 API 推断状态；不直接删除数据库行或转码目录。
func (s *HLS) SessionEnded(id string) { s.mu.Lock(); defer s.mu.Unlock(); delete(s.sessions, id) }

// track 为 id 记录 variant；nil 用于主列表复用，移动高清档之间允许短暂并行，返回独立状态副本。
func (s *HLS) track(id string, variant *int) hlsAPIState {
	s.mu.Lock()
	defer s.mu.Unlock()
	state := s.sessions[id]
	if state == nil {
		state = &hlsAPIState{}
		s.sessions[id] = state
	}
	// 同一移动会话刷新主清单不代表切档。保留当前分片位置和前台已注册的等待者。
	if variant == nil && state.lastVariant != nil && s.mobileVariant(*state.lastVariant) {
		return *state
	}
	if s.rejectPreviousVariant(state.lastVariant, variant) {
		s.worker.RejectHLS(fmt.Sprintf("%s:%d:", id, *state.lastVariant), "Variant changed")
	}
	state.lastVariant = variant
	return *state
}

// segmentation 从原 packet/timebase 计算帧与分片长度，非法元数据返回内部错误而非伪造可播放视频。
func (s *HLS) segmentation(asset domain.HLSStream) (fps float64, frames, count int, duration float64, err error) {
	if asset.Width <= 0 || asset.Height <= 0 || asset.TotalDuration <= 0 || asset.TimeBase <= 0 || asset.PacketCount <= 0 || asset.OutputFrames <= 0 {
		return 0, 0, 0, 0, errors.New("invalid HLS stream metadata")
	}
	fps = float64(asset.PacketCount) * float64(asset.TimeBase) / float64(asset.TotalDuration)
	frames = int(math.Ceil(float64(s.constants.SegmentDuration) * fps))
	count = int(math.Ceil(float64(asset.OutputFrames) / float64(frames)))
	duration = float64(frames) / fps
	return
}

// Media 在 ctx 下读取 id/sessionID 的真实关联并生成 variant 播放列表；position 可选地提示第一次预热位置。
func (s *HLS) Media(ctx context.Context, actor domain.Actor, id, sessionID string, variant int, position *float64) (string, error) {
	if !s.permitsVariant(actor, id, sessionID, variant) {
		return "", fault(domain.Missing, "Variant not found")
	}
	if e := s.requireView(ctx, actor, id); e != nil {
		return "", e
	}
	asset, e := s.store.HLSMetadata(ctx, id, sessionID)
	if errors.Is(e, ports.ErrNotFound) {
		return "", fault(domain.Missing, "Asset not found or metadata not yet ready for streaming")
	}
	if e != nil {
		return "", e
	}
	fps, frames, count, duration, e := s.segmentation(asset)
	if e != nil {
		return "", e
	}
	s.mu.Lock()
	state := s.sessions[sessionID]
	shouldWarm := state == nil || state.lastVariant == nil
	index := 0
	if position != nil {
		index = int(math.Min(math.Max(math.Floor(*position/duration), 0), float64(count-1)))
	} else if state != nil && state.lastSegment != nil {
		index = *state.lastSegment + 1
	}
	s.mu.Unlock()
	if shouldWarm {
		if e = s.worker.SendHLS(ctx, "HlsSegmentRequest", domain.HLSEvent{SessionID: sessionID, AssetID: id, VariantIndex: &variant, SegmentIndex: &index}); e != nil {
			return "", e
		}
	}
	lines := []string{"#EXTM3U", fmt.Sprintf("#EXT-X-VERSION:%d", s.constants.Version), "#EXT-X-INDEPENDENT-SEGMENTS", fmt.Sprintf("#EXT-X-TARGETDURATION:%d", s.constants.SegmentDuration), "#EXT-X-MEDIA-SEQUENCE:0", "#EXT-X-PLAYLIST-TYPE:VOD", "#EXT-X-MAP:URI=\"init.mp4\""}
	for i := 0; i < count; i++ {
		length := duration
		if i == count-1 {
			length = float64(asset.OutputFrames-frames*(count-1)) / fps
		}
		lines = append(lines, fmt.Sprintf("#EXTINF:%.6f,", length), fmt.Sprintf("seg_%d.m4s", i))
	}
	return strings.Join(append(lines, "#EXT-X-ENDLIST", ""), "\n"), nil
}

// Segment 在 ctx 下检查 actor/id 和有效会话，先注册回执再复查文件；initHint 只用于 init 的 seek 推断。
func (s *HLS) Segment(ctx context.Context, actor domain.Actor, id, sessionID string, variant int, filename string, initHint *int) (MediaDownload, error) {
	if !s.permitsVariant(actor, id, sessionID, variant) {
		return MediaDownload{}, fault(domain.Missing, "Variant not found")
	}
	if e := s.requireView(ctx, actor, id); e != nil {
		return MediaDownload{}, e
	}
	if _, e := s.store.HLSActiveSession(ctx, sessionID); e != nil {
		if errors.Is(e, ports.ErrNotFound) {
			return MediaDownload{}, fault(domain.Missing, "Session not found")
		}
		return MediaDownload{}, e
	}
	state := s.track(sessionID, &variant)
	isInit := filename == "init.mp4"
	index := 0
	if isInit {
		if initHint != nil {
			index = *initHint
		} else if state.lastSegment != nil {
			index = *state.lastSegment + 1
		}
	} else {
		if _, e := fmt.Sscanf(filename, "seg_%d.m4s", &index); e != nil {
			return MediaDownload{}, e
		}
		s.mu.Lock()
		if current := s.sessions[sessionID]; current != nil {
			current.lastSegment = &index
		}
		s.mu.Unlock()
	}
	event := domain.HLSEvent{SessionID: sessionID, AssetID: id, VariantIndex: &variant, SegmentIndex: &index}
	if e := s.worker.SendHLS(ctx, "HlsHeartbeat", domain.HLSEvent{SessionID: sessionID, VariantIndex: &variant, SegmentIndex: &index}); e != nil {
		return MediaDownload{}, e
	}
	if !s.files.ReadyHLS(ctx, actor.User.ID, sessionID, variant, filename, isInit) {
		key := fmt.Sprintf("%s:%d:%d", sessionID, variant, index)
		if isInit {
			key = fmt.Sprintf("%s:%d:init", sessionID, variant)
		}
		pending := s.worker.ListenHLS(key, 15*time.Second)
		defer pending.Close()
		if !s.files.ReadyHLS(ctx, actor.User.ID, sessionID, variant, filename, isInit) {
			if e := s.worker.SendHLS(ctx, "HlsSegmentRequest", event); e != nil {
				return MediaDownload{}, e
			}
			if e := pending.Wait(ctx); e != nil {
				if e.Error() == "Request timed out" {
					return MediaDownload{}, fault(domain.GatewayTimeout, "HLS segment was not ready before the request timed out")
				}
				return MediaDownload{}, e
			}
		}
		if isInit && !s.files.ReadyHLS(ctx, actor.User.ID, sessionID, variant, filename, true) {
			return MediaDownload{}, fault(domain.Unavailable, "HLS initialization is not ready")
		}
	}
	file, e := s.files.OpenHLS(ctx, actor.User.ID, sessionID, variant, filename)
	if e != nil {
		return MediaDownload{}, fault(domain.Missing, "Not Found")
	}
	return MediaDownload{Stream: file.Stream, Stat: file.Stat, ContentType: "video/mp4"}, nil
}

// mainPlaylist 按原固定索引/带宽排序为 sessionID 生成列表；prefix 只由 Fork 入口选择，preview 控制无声声明。
func (s *HLS) mainPlaylist(sessionID, prefix string, asset domain.HLSStream, settings hlsSettings, preview bool) (string, error) {
	fps, _, _, _, e := s.segmentation(asset)
	if e != nil {
		return "", e
	}
	source := min(asset.Width, asset.Height)
	target := max(source, s.constants.Variants[0].Resolution)
	indices := make([]int, len(s.constants.Variants))
	for i := range indices {
		indices[i] = i
	}
	sort.SliceStable(indices, func(i, j int) bool {
		if settings.mobileHD {
			return s.constants.Variants[indices[i]].Bitrate > s.constants.Variants[indices[j]].Bitrate
		}
		return s.constants.Variants[indices[i]].Bitrate < s.constants.Variants[indices[j]].Bitrate
	})
	lines := []string{"#EXTM3U", fmt.Sprintf("#EXT-X-VERSION:%d", s.constants.Version), "#EXT-X-INDEPENDENT-SEGMENTS"}
	useMobile := settings.mobileHD && containsHLS(settings.VideoCodecs, "hevc")
	for _, index := range indices {
		if s.constants.Variants[index] == mobileHEVC[2] {
			continue
		}
		if s.mobileVariant(index) != useMobile {
			continue
		}
		variant := s.constants.Variants[index]
		if variant.Resolution > target || !containsHLS(settings.VideoCodecs, variant.Codec) || !(preview && variant.Resolution == s.constants.PreviewResolution) && !containsHLS(settings.Resolutions, variant.Resolution) {
			continue
		}
		size := variant.Resolution
		if source <= size && asset.Width%2 == 0 && asset.Height%2 == 0 {
			size = source
		}
		larger := int(math.Floor(float64(size)*float64(max(asset.Width, asset.Height))/float64(source) + 0.5))
		larger -= larger % 2
		width, height := larger, size
		vertical := (asset.Height > asset.Width) != (asset.Rotation == 90 || asset.Rotation == -90)
		if vertical {
			width, height = height, width
		}
		codec := s.codecString(variant.Codec, width, height, fps)
		if !preview {
			codec += ",mp4a.40.2"
		}
		lines = append(lines, fmt.Sprintf("#EXT-X-STREAM-INF:BANDWIDTH=%d,RESOLUTION=%dx%d,CODECS=\"%s\",VIDEO-RANGE=SDR,FRAME-RATE=%.3f", int(math.Floor(float64(variant.Bitrate)*1.35+0.5)), width, height, codec, fps), fmt.Sprintf("%s%s/%d/playlist.m3u8", prefix, sessionID, index))
	}
	if len(lines) == 3 {
		return "", fault(domain.Missing, "No supported variants for this video")
	}
	return strings.Join(append(lines, ""), "\n"), nil
}

// containsHLS 比较已校验的 list 中是否含 value，保留数字/字符串类型，不做模糊匹配。
func containsHLS[T comparable](list []T, value T) bool {
	for _, item := range list {
		if item == value {
			return true
		}
	}
	return false
}

// codecString 用原 level 表为 codec/width/height/fps 选择声明，H264 使用宏块，其余使用样本数。
func (s *HLS) codecString(codec string, width, height int, fps float64) string {
	frame := float64(width * height)
	levels := s.constants.AV1
	prefix, suffix := "av01.0.", ".08"
	if codec == "h264" {
		frame = math.Ceil(float64(width)/16) * math.Ceil(float64(height)/16)
		levels = s.constants.H264
		prefix, suffix = "avc1.6400", ""
	} else if codec == "hevc" {
		levels = s.constants.HEVC
		prefix, suffix = "hvc1.1.6.", ".B0"
	}
	selected := levels[len(levels)-1]
	for _, level := range levels {
		if frame <= level.MaxFrame && frame*fps <= level.MaxRate {
			selected = level
			break
		}
	}
	return prefix + selected.Token + suffix
}
