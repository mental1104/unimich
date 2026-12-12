package socketio

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/mental1104/immich/server/internal/adapters/events"
	"github.com/mental1104/immich/server/internal/domain"
)

// 验证真实 Engine.IO 帧、管理权限和 Worker 的账号房间投递；使用独立 Valkey。
func TestMobileSocket(t *testing.T) {
	addr := os.Getenv("MOBILE_TEST_VALKEY")
	if addr == "" {
		t.Skip("requires isolated Valkey")
	}
	auth := func(_ context.Context, r *http.Request) (domain.Actor, error) {
		id := r.Header.Get("X-Fixture")
		return domain.Actor{User: domain.User{ID: id, IsAdmin: id == "admin"}, Session: &domain.Session{ID: id}}, nil
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	s, err := New(t.Context(), addr, "", "", 0, auth, nil)
	must(err)
	defer s.Close()
	srv := httptest.NewServer(s)
	defer srv.Close()
	read := func(ws *websocket.Conn, prefix string) string {
		t.Helper()
		must(ws.SetReadDeadline(time.Now().Add(3 * time.Second)))
		_, data, err := ws.ReadMessage()
		must(err)
		if !strings.HasPrefix(string(data), prefix) {
			t.Fatalf("expected %s got %s", prefix, data)
		}
		return string(data)
	}
	send := func(ws *websocket.Conn, data string) {
		t.Helper()
		must(ws.WriteMessage(websocket.TextMessage, []byte(data)))
	}
	connect := func(id string) *websocket.Conn {
		ws, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http")+"/api/socket.io/?EIO=4&transport=websocket", http.Header{"X-Fixture": {id}})
		must(err)
		read(ws, "0{")
		send(ws, "40")
		read(ws, "40")
		read(ws, `42["on_server_version"`)
		return ws
	}
	user := connect("user")
	defer user.Close()
	admin := connect("admin")
	defer admin.Close()
	send(user, `42["MobileDevicesRequestV1"]`)
	send(user, `42["MobileHeartbeatV1",{"model":"iPhone16,1","state":"background","system":"iOS 27","version":"1.0"}]`)
	read(user, `42["MobileHeartbeatAckV1"`)
	send(admin, `42["MobileDevicesRequestV1"]`)
	result := read(admin, `42["MobileDevicesV1"`)
	if !strings.Contains(result, "iPhone16,1") || strings.Contains(result, "session") {
		t.Fatal(result)
	}
	s.WatchMobileChanges(func(context.Context, string) ([]domain.MobileChange, string, error) {
		return []domain.MobileChange{{Owner: "user", Revision: "1", ID: "first", Month: "2026-12"}, {Owner: "other", Revision: "2", ID: "foreign"}, {Owner: "user", Revision: "3", ID: "deleted"}}, "0", nil
	})
	read(user, `42["MobileAssetChangedV1",{"id":"first","month":"2026-12"}]`)
	read(user, `42["MobileAssetChangedV1",{"id":"deleted"}]`)
	time.Sleep(1100 * time.Millisecond) // 下一轮重读不得重复发出，也不得混入另一账号。
	bus, err := events.NewConfigBus(addr, "", "", 0)
	must(err)
	defer bus.Close()
	must(bus.SendWorkerFollowUp(t.Context(), "user", "on_upload_success", json.RawMessage(`{"id":"fixture","ownerId":"user"}`)))
	read(user, `42["on_upload_success"`)
	must(admin.SetReadDeadline(time.Now().Add(250 * time.Millisecond)))
	if _, _, err := admin.ReadMessage(); err == nil {
		t.Fatal("cross-account delivery")
	}
}
