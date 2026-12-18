package application

import (
	"context"
	"fmt"
	"github.com/mental1104/immich/server/internal/domain"
	"strings"
)

type originalRateStore interface {
	HLSOriginalRate(context.Context, string, string) (int, error)
}

func originalViewer(actor domain.Actor) bool {
	return actor.Session != nil && actor.Key == nil && actor.SharedLink == nil && actor.User.ID != ""
}

// OriginalPlaylist 保持 1080p 作为首选项，客户端可根据实际吞吐升降档。
func (s *HLS) OriginalPlaylist(ctx context.Context, actor domain.Actor, id, playbackID string) (string, error) {
	body, err := s.MobilePlaylist(ctx, actor, id, playbackID)
	if err != nil || !originalViewer(actor) || playbackID == "" {
		return body, err
	}
	store, ok := s.store.(originalRateStore)
	if !ok {
		return body, nil
	}
	session := reusableHLSID(actor, id, playbackID)
	index := len(s.constants.Variants) - 1
	path := "../../../../assets/" + id + "/video/stream/" + session + "/"
	if !strings.Contains(body, fmt.Sprintf("\n%s%d/playlist.m3u8\n", path, index-1)) {
		return body, nil
	}
	rate, err := store.HLSOriginalRate(ctx, id, actor.User.ID)
	if err != nil || rate <= 0 {
		return body, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	state := s.sessions[session]
	if state == nil {
		return body, nil
	}
	state.originalOwner = actor.User.ID
	state.originalAsset = id
	return body + fmt.Sprintf("#EXT-X-STREAM-INF:BANDWIDTH=%d,AVERAGE-BANDWIDTH=%d,RESOLUTION=3840x2160,CODECS=\"hvc1.2.4.H150.B0,mp4a.40.2\",VIDEO-RANGE=SDR,FRAME-RATE=59.940\n%s%d/playlist.m3u8\n", rate*135/100, rate, path, index), nil
}

func (s *HLS) permitsVariant(actor domain.Actor, id, session string, variant int) bool {
	if variant != len(s.constants.Variants)-1 {
		return true
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	state := s.sessions[session]
	return originalViewer(actor) && state != nil && state.originalOwner == actor.User.ID && state.originalAsset == id
}
