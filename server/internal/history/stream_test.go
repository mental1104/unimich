package history

import (
	"bytes"
	"context"
	"crypto/sha256"
	"io"
	"net"
	"testing"
	"time"
)

func TestManifestAndDisconnect(t *testing.T) {
	a, b := net.Pipe()
	done := make(chan struct{})
	go func() { register(a); close(done) }()
	id := sha256.Sum256([]byte("old"))
	if err := Send(b, append([]byte{1, 1}, id[:]...)); err != nil {
		t.Fatal(err)
	}
	wait := func() {
		select {
		case c := <-pool:
			c.release <- true
		case <-time.After(time.Second):
			t.Fatal("peer not ready")
		}
	}
	wait()
	bad := func() ([]byte, error) { t.Fatal("unexpected transfer"); return nil, nil }
	for _, tc := range []struct {
		id string
		op Op
	}{{"new", Pair}, {"old", ReadDate}, {"old", AuditDate}} {
		Try(context.Background(), tc.id, tc.op, bad, 1)
	}
	go func() {
		defer b.Close()
		var op [1]byte
		for i := 0; i < 2; i++ {
			if _, e := io.ReadFull(b, op[:]); e != nil || Op(op[0]) != Pair {
				return
			}
			data, e := Receive(b, 20)
			if e != nil || string(data) != "input" {
				return
			}
			if i == 0 {
				Send(b, []byte("match"))
			}
		}
	}()
	for _, want := range []string{"match", ""} {
		var got []byte
		used := false
		for start := time.Now(); !used && time.Since(start) < time.Second; {
			got = Try(context.Background(), "old", Pair, func() ([]byte, error) { used = true; return []byte("input"), nil }, 10)
			if !used {
				time.Sleep(time.Millisecond)
			}
		}
		if !used || string(got) != want {
			t.Fatalf("got %q want %q", got, want)
		}
	}
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("connection leaked")
	}
	if _, e := Receive(bytes.NewReader([]byte{255, 255, 255, 255}), 64); e == nil {
		t.Fatal("accepted oversized frame")
	}
}
