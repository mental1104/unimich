package application

import (
	"fmt"
	"github.com/mental1104/immich/server/internal/domain"
	"os"
	"path/filepath"
	"testing"
)

func TestHLSOriginalAccess(t *testing.T) {
	s, err := NewHLS(nil, nil, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	a := domain.Actor{Session: &domain.Session{}, User: domain.User{ID: "owner"}}
	s.sessions["session"] = &hlsAPIState{originalOwner: "owner", originalAsset: "asset"}
	if len(s.constants.Variants) != 22 || s.originalVariantIndex() != 20 || !s.permitsVariant(a, "asset", "session", 20) || s.permitsVariant(a, "other", "session", 20) || s.permitsVariant(a, "asset", "wrong", 20) {
		t.Fatal("variant binding")
	}
	for _, actor := range []domain.Actor{{Session: a.Session, User: domain.User{ID: "other"}}, {User: a.User}, {Session: a.Session, User: a.User, Key: &domain.APIKey{}}, {Session: a.Session, User: a.User, SharedLink: &domain.SharedLink{}}} {
		if s.permitsVariant(actor, "asset", "session", 20) {
			t.Fatal("non-owner session")
		}
	}
	lo, hi := 19, 20
	if s.rejectPreviousVariant(&lo, &hi) {
		t.Fatal("adaptive transition")
	}
	s.SessionEnded("session")
	if s.permitsVariant(a, "asset", "session", 20) {
		t.Fatal("ended")
	}
}

func TestHLSOriginalParts(t *testing.T) {
	const p = "#EXTINF:0.500500,\n"
	if !validOriginalParts(p+p, 60) || !validOriginalParts(p+"#EXTINF:0.016683,\n", 31) || validOriginalParts(p, 60) || validOriginalParts(p+p, 30) || validOriginalParts("#EXTINF:NaN,", 30) || validOriginalParts("#EXTINF:1.001,", 60) {
		t.Fatal("fragment timing")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "seg_8.m4s")
	if joinOriginalParts(dir, path, 0, 2) == nil {
		t.Fatal("missing part")
	}
	for name, value := range map[string]string{"part_0.m4s": "first", "part_1.m4s": "second"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := joinOriginalParts(dir, path, 0, 2); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != "firstsecond" {
		t.Fatal("wrong order")
	}
}

func TestHLSOriginalWindow(t *testing.T) {
	dir := t.TempDir()
	for i := 0; i < 52; i++ {
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("seg_%d.m4s", i)), []byte("data"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"init.mp4", "seg_notes.m4s"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("data"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := pruneHLSSegments(dir, 0, 3, 48); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 50 {
		t.Fatal("window size", len(entries), err)
	}
	for _, name := range []string{"init.mp4", "seg_notes.m4s", "seg_0.m4s", "seg_3.m4s"} {
		if !hlsNonempty(filepath.Join(dir, name)) {
			t.Fatal(name)
		}
	}
}

func TestHLSMobileWindow(t *testing.T) {
	dir := t.TempDir()
	for i := 0; i < 68; i++ {
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("seg_%d.m4s", i)), []byte("data"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := pruneHLSSegments(dir, 60, 67, 60); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 60 {
		t.Fatal("window size", len(entries), err)
	}
	for i := 60; i < 68; i++ {
		if !hlsNonempty(filepath.Join(dir, fmt.Sprintf("seg_%d.m4s", i))) {
			t.Fatal(i)
		}
	}
}
