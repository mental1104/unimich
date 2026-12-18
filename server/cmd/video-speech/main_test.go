package main

import (
	"os"
	"testing"
)

func TestRoutes(t *testing.T) {
	t.Chdir(t.TempDir())
	for _, file := range []string{"done.subtitles.json", "retry.retry", "partial.srt", "bad.failed.json"} {
		if err := os.WriteFile(file, nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	files, _ := os.ReadDir(".")
	jobs := []asset{{key: "done"}, {key: "bad"}, {key: "old"}, {key: "retry", incremental: true}, {key: "partial", incremental: true}}
	s, n := selectJob(jobs, files, false)
	_, g := selectJob(jobs, files, true)
	if n.key != "partial" || g.key != "old" || s.NAS != 2 || s.GPU != 1 || s.Failed != 1 || s.Subtitles != 1 {
		t.Fatal(s, n, g)
	}
}
func TestVoice(t *testing.T) {
	if _, err := parseVAD(nil); err == nil {
		t.Fatal("missing output")
	}
	if s, err := parseVAD([]byte("Detected 0 speech segments:")); err != nil || len(s) != 0 {
		t.Fatal(s)
	}
	v, err := parseVAD([]byte("Detected 1 speech segments:\nSpeech segment 0: start = 12.00, end = 128.00"))
	if err != nil || v[0] != (span{120, 1280}) {
		t.Fatal(v)
	}
	data := []byte(`{"result":{"language":"zh"},"transcription":[{"offsets":{"from":120,"to":1400},"text":"你好","tokens":[{"p":0.9}]},{"offsets":{"from":1500,"to":1700},"text":"误判","tokens":[{"p":0.9}]}]}`)
	r, err := captions(data, v, 1800)
	if err != nil || string(r.srt()) != "1\n00:00:00,120 --> 00:00:01,400\n你好\n\n" {
		t.Fatal(r)
	}
	r, err = captions(data, []span{{2400, 3100}}, 4000)
	if err != nil || r.State != "uncertain" || len(r.srt()) != 0 {
		t.Fatal(r)
	}
}

func TestLeadingSilence(t *testing.T) {
	data := []byte(`{"result":{"language":"zh"},"transcription":[{"offsets":{"from":0,"to":9340},"text":"今天下午三点","tokens":[{"p":0.95}]}]}`)
	r, err := captions(data, []span{{3010, 4610}, {4800, 9470}}, 11500)
	if err != nil || len(r.Cues) != 1 || r.Cues[0].StartMS != 2910 || r.Cues[0].EndMS != 9340 {
		t.Fatal(r, err)
	}
}
