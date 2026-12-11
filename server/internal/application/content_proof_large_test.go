package application

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"github.com/mental1104/immich/server/internal/domain"
	"os"
	"testing"
	"time"
)

func TestContentProofLargeStreamsBeyondLegacyLimit(t *testing.T) {
	data := bytes.Repeat([]byte("large-synthetic-video"), 3500000)
	sources := &proofTestSources{data: data, delay: 350 * time.Millisecond}
	files := &proofTestFiles{root: t.TempDir()}
	media := NewMedia(&proofTestStore{}, files, nil, nil, nil)
	service := NewContentProofs(context.Background(), media, sources)
	defer service.Close()
	actor := domain.Actor{User: domain.User{ID: "large-owner"}}
	digest := sha256.Sum256(data)
	if _, err := service.Issue(context.Background(), actor, hex.EncodeToString(digest[:]), int64(len(data)), "large.mp4"); err == nil {
		t.Fatal("Legacy contract unexpectedly changed")
	}
	challenge, err := service.Issue(context.Background(), actor, hex.EncodeToString(digest[:]), int64(len(data)), "large.mp4", true)
	if err != nil || challenge.ExpiresIn < 3600 || sources.reads.Load() != 0 {
		t.Fatal("Large preflight rejected or queried existence", err)
	}
	state := service.challenges[challenge.ID]
	mac := hmac.New(sha256.New, state.nonce)
	mac.Write(data)
	file, err := service.verifyFile(context.Background(), actor, state, mac.Sum(nil))
	if err != nil || file == nil || file.Size != int64(len(data)) {
		t.Fatal("Large proof failed after legacy 250ms deadline", err)
	}
	if err = media.Discard(*file); err != nil {
		t.Fatal(err)
	}
	entries, _ := os.ReadDir(files.root)
	if len(entries) != 0 {
		t.Fatal("Staging leaked")
	}
}

func TestContentProofLargeJobOwnershipBusyAndCancellation(t *testing.T) {
	parent, cancel := context.WithCancel(context.Background())
	service := NewContentProofs(parent, NewMedia(&proofTestStore{}, &proofTestFiles{root: t.TempDir()}, nil, nil, nil), &proofTestSources{})
	defer service.Close()
	actor := domain.Actor{User: domain.User{ID: "actor"}}
	challenge, err := service.Issue(parent, actor, hex.EncodeToString(make([]byte, 32)), 1<<35, "large.mp4", true)
	if err != nil {
		t.Fatal(err)
	}
	proof := hex.EncodeToString(make([]byte, 32))
	reply, err := service.StartVerification(parent, actor, challenge.ID, proof, time.Now(), time.Now(), false, false, nil)
	if err != nil || reply.Status != "processing" {
		t.Fatal(reply, err)
	}
	if _, err = service.Verification(domain.Actor{User: domain.User{ID: "foreign"}}, challenge.ID); err == nil {
		t.Fatal("Foreign polling accepted")
	}
	repeated, err := service.StartVerification(parent, actor, challenge.ID, proof, time.Now(), time.Now(), false, false, nil)
	if err != nil || repeated.Status != "processing" {
		t.Fatal("Retry did not reuse original job", err)
	}
	another, err := service.Issue(parent, actor, proof, 1<<35, "other.mp4", true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = service.StartVerification(parent, actor, another.ID, proof, time.Now(), time.Now(), false, false, nil); err == nil {
		t.Fatal("Busy verification admitted or silently fell back")
	}
	cancel()
	service.Close()
	result, err := service.Verification(actor, challenge.ID)
	if err != nil || result.Status != "retry-required" {
		t.Fatal("Cancellation allowed original upload", result, err)
	}
}
