package socketio

import (
	"context"
	"regexp"
	"sort"
	"sync"
	"time"

	"github.com/mental1104/immich/server/internal/domain"
	"github.com/zishang520/socket.io/servers/socket/v3"
)

const mobileTTL = 15 * time.Second

type mobileInfo struct {
	Model    string    `json:"model"`
	System   string    `json:"system"`
	Version  string    `json:"version"`
	State    string    `json:"state"`
	LastSeen time.Time `json:"lastSeen"`
}

type mobileConnection struct {
	mobileInfo
	socketID string
	owner    string
	send     func(domain.MobileChange)
}

// 单 API 实例中的在线快照。会话 ID 只用于重连去重，绝不返回管理页面。
type mobileRegistry struct {
	mu       sync.Mutex
	sessions map[string]mobileConnection
}

var mobileLabel = regexp.MustCompile(`^[a-zA-Z0-9.,() _+-]{1,64}$`)

func (r *mobileRegistry) beat(session string, c mobileConnection, fields map[string]any, now time.Time) bool {
	model, _ := fields["model"].(string)
	system, _ := fields["system"].(string)
	version, _ := fields["version"].(string)
	state, _ := fields["state"].(string)
	if !mobileLabel.MatchString(model) || !mobileLabel.MatchString(system) || !mobileLabel.MatchString(version) || (state != "foreground" && state != "background") {
		return false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.sessions == nil {
		r.sessions = map[string]mobileConnection{}
	}
	c.mobileInfo = mobileInfo{model, system, version, state, now}
	r.sessions[session] = c
	return true
}

func (r *mobileRegistry) remove(session, peer string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.sessions[session].socketID == peer {
		delete(r.sessions, session)
	}
}

func (r *mobileRegistry) list(now time.Time) []mobileInfo {
	r.mu.Lock()
	defer r.mu.Unlock()
	result := make([]mobileInfo, 0, len(r.sessions))
	for id, c := range r.sessions {
		if now.Sub(c.LastSeen) >= mobileTTL {
			delete(r.sessions, id)
			continue
		}
		result = append(result, c.mobileInfo)
	}
	sort.Slice(result, func(i, j int) bool {
		if result[i].Model != result[j].Model {
			return result[i].Model < result[j].Model
		}
		return result[i].LastSeen.After(result[j].LastSeen)
	})
	return result
}

// 普通 Engine.IO ping/pong 不能替代 App 心跳。仅已登录的管理会话可主动读取在线设备。
func (s *Server) bindMobile(peer *socket.Socket, actor domain.Actor, auth Authenticator) {
	session, id := actor.Session.ID, string(peer.Id())
	peer.On("disconnect", func(...any) { s.mobile.remove(session, id) })
	peer.On("MobileHeartbeatV1", func(args ...any) {
		if len(args) != 1 {
			return
		}
		fields, _ := args[0].(map[string]any)
		now := time.Now().UTC()
		if exp := actor.Session.ExpiresAt; exp != nil && !now.Before(*exp) {
			s.mobile.remove(session, id)
			return
		}
		c := mobileConnection{socketID: id, owner: actor.User.ID, send: func(change domain.MobileChange) { _ = peer.Emit("MobileAssetChangedV1", change) }}
		if s.mobile.beat(session, c, fields, now) {
			_ = peer.Emit("MobileHeartbeatAckV1", true)
		}
	})
	if !actor.User.IsAdmin {
		return
	}
	var pollMu sync.Mutex
	var last time.Time
	peer.On("MobileDevicesRequestV1", func(...any) {
		pollMu.Lock()
		defer pollMu.Unlock()
		if time.Since(last) < time.Second {
			return
		}
		last = time.Now()
		ctx, cancel := context.WithTimeout(s.ctx, 3*time.Second)
		defer cancel()
		current, err := auth(ctx, peer.Request().Request())
		if err != nil || current.Session == nil || current.Session.ID != session || !current.User.IsAdmin {
			return
		}
		_ = peer.Emit("MobileDevicesV1", s.mobile.list(time.Now().UTC()))
	})
}
