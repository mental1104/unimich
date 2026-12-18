package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestStreamFrames(t *testing.T) {
	var buf bytes.Buffer
	dir := t.TempDir()
	file := filepath.Join(dir, "input")
	if err := os.WriteFile(file, bytes.Repeat([]byte{1}, 100), 0600); err != nil {
		t.Fatal(err)
	}
	if err := sendWave(&buf, openWave(t, file), 1); err != nil {
		t.Fatal(err)
	}
	frame := buf.Bytes()
	for i, b := range [][]byte{frame[:2], frame[:8], frame[:60], frame} {
		seq := uint32(1)
		if i == 3 {
			seq = 2
		}
		if receiveWave(bytes.NewReader(b), filepath.Join(t.TempDir(), "audio"), seq) == nil {
			t.Fatal("accepted invalid frame", i)
		}
	}
}

func TestDispatch(t *testing.T) {
	var in, out bytes.Buffer
	for i := 1; i <= 5; i++ {
		path := filepath.Join(t.TempDir(), "input")
		if err := os.WriteFile(path, bytes.Repeat([]byte{byte(i)}, 100), 0600); err != nil {
			t.Fatal(err)
		}
		if err := sendWave(&in, openWave(t, path), uint32(i)); err != nil {
			t.Fatal(err)
		}
	}
	err := dispatch(t.Context(), 3, &in, &out, func(_ context.Context, dir, _ string, gpu bool) (result, error) {
		b, e := os.ReadFile(filepath.Join(dir, "audio.wav"))
		if e != nil || !gpu {
			return result{}, invalid
		}
		return result{State: "subtitles", Cues: []cue{{StartMS: int(b[0])}}}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	dec := json.NewDecoder(&out)
	seen := map[uint32]bool{}
	for i := 0; i < 5; i++ {
		var msg reply
		if err := dec.Decode(&msg); err != nil || seen[msg.Seq] || msg.Result.Device != "cuda" || int(msg.Seq) != msg.Result.Cues[0].StartMS {
			t.Fatal(err, msg)
		}
		seen[msg.Seq] = true
	}
}

func TestStreamIdentity(t *testing.T) {
	jobs := map[uint32]pendingJob{1: {a: asset{id: "first"}}, 2: {a: asset{id: "second"}}}
	good := reply{2, result{State: "noSpeech", Device: "cuda"}}
	for _, m := range []reply{{3, good.Result}, {1, result{State: "noSpeech", Device: "nas"}}, {2, result{State: "subtitles", Device: "cuda"}}} {
		if _, err := accept(jobs, m); err == nil {
			t.Fatal("invalid response accepted")
		}
	}
	j, err := accept(jobs, good)
	if err != nil || j.a.id != "second" || len(jobs) != 1 {
		t.Fatal(j, err)
	}
	if _, err := accept(jobs, good); err == nil {
		t.Fatal("duplicate reply")
	}
}

func TestAvailable(t *testing.T) {
	t.Chdir(t.TempDir())
	pending := map[uint32]pendingJob{1: {a: asset{key: "busy"}}}
	jobs := available([]asset{{key: "new"}, {key: "busy"}, {key: "new"}, {key: "inc", incremental: true}, {key: "old", state: "noAudio"}}, pending)
	delete(pending, 1)
	if len(jobs) != 1 || jobs[0].key != "new" {
		t.Fatal(jobs)
	}
}

func openWave(t *testing.T, path string) *os.File {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { f.Close() })
	return f
}
