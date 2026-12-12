package socketio

import (
	"testing"
	"time"
)

func TestMobileHeartbeatExpiryAndReconnect(t *testing.T) {
	var r mobileRegistry
	now := time.Now()
	fields := map[string]any{"system": "iOS 27.2", "model": "iPhone16,1", "version": "3.4.2", "state": "foreground"}
	if !r.beat("s", mobileConnection{socketID: "a"}, fields, now) {
		t.Fatal("heartbeat rejected")
	}
	fields["state"] = "background"
	r.beat("s", mobileConnection{socketID: "b"}, fields, now.Add(5*time.Second))
	r.remove("s", "a")
	if got := r.list(now.Add(19 * time.Second)); len(got) != 1 || got[0].State != "background" {
		t.Fatal(got)
	}
	if got := r.list(now.Add(20 * time.Second)); len(got) != 0 {
		t.Fatal("stale device")
	}
	r.beat("s", mobileConnection{socketID: "c"}, fields, now)
	r.remove("s", "c")
	if len(r.list(now)) != 0 {
		t.Fatal("disconnected")
	}
	fields["model"] = "<script>"
	if r.beat("s", mobileConnection{socketID: "d"}, fields, now) {
		t.Fatal("invalid label")
	}
}
