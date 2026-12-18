package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestPumpPublishesWhileReaderIsBusy(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	queue := make(chan stagedWave)
	replies := make(chan reply, 1)
	replies <- reply{Seq: 2, Result: result{State: "noSpeech", Device: "cuda"}}
	pending := map[uint32]pendingJob{1: {a: asset{id: "one"}}, 2: {a: asset{id: "two"}}}
	seq := uint32(2)
	err := pump(ctx, queue, replies, pending, &seq, io.Discard, func(j pendingJob, r result, e error) error {
		if j.a.id != "two" || r.State != "noSpeech" || e != nil {
			t.Fatal("misrouted")
		}
		close(queue)
		return nil
	})
	if err != nil || len(pending) != 1 || pending[1].a.id != "one" {
		t.Fatal(err, pending)
	}
	close(replies)
	if !errors.Is(pump(ctx, nil, replies, pending, &seq, io.Discard, nil), io.ErrUnexpectedEOF) {
		t.Fatal("lost disconnect")
	}
}

func TestPumpSkipsAndCloses(t *testing.T) {
	file := filepath.Join(t.TempDir(), "test.wav")
	data := bytes.Repeat([]byte{5}, 96)
	if err := os.WriteFile(file, data, 0600); err != nil {
		t.Fatal(err)
	}
	f := openWave(t, file)
	q := make(chan stagedWave, 3)
	q <- stagedWave{}
	q <- stagedWave{err: badAudio}
	q <- stagedWave{pendingJob: pendingJob{a: asset{id: "three"}}, file: f}
	close(q)
	var seq uint32
	var out bytes.Buffer
	var seen []error
	pending := map[uint32]pendingJob{}
	err := pump(t.Context(), q, nil, pending, &seq, &out, func(_ pendingJob, r result, e error) error {
		if r.State != "noAudio" {
			t.Fatal("wrong state")
		}
		seen = append(seen, e)
		return nil
	})
	if err != nil || len(seen) != 2 || seen[0] != nil || seen[1] != badAudio || seq != 1 || pending[1].a.id != "three" || out.Len() != 104 {
		t.Fatal(err, seen, pending)
	}
	if _, err := f.Stat(); err == nil {
		t.Fatal("leaked file")
	}
}

func TestFastAudioContainer(t *testing.T) {
	if os.Getenv("SPEECH_SMOKE") != "1" {
		t.Skip("requires speech image")
	}
	dir := t.TempDir()
	path := "/app/samples/jfk.wav"
	f, err := decodeDirect(t.Context(), path, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if files, err := os.ReadDir(dir); err != nil || len(files) != 0 {
		t.Fatal("named audio left behind")
	}
	old, err := stage(t.Context(), asset{path: path}, "")
	if err != nil || old == nil {
		t.Fatal(err)
	}
	defer old.Close()
	b, err := io.ReadAll(f)
	ref, e := io.ReadAll(old)
	if err != nil || e != nil || len(b) == 0 || !bytes.Equal(b, ref) {
		t.Fatal("audio differs")
	}
}
