package main

import (
	"encoding/json"
	"github.com/mental1104/immich/server/internal/ports"
	"log"
	"os"
	"path/filepath"
	"time"
)

// 进度由持有索引锁的单路调度器发布。只读管理面故障不影响分析检查点。
type tracker struct {
	ports.PhotographyProgress
	path string
	last time.Time
}

func (p *tracker) flush(phase string) {
	if p.path == "" {
		return
	}
	p.GeneratedAt = time.Now().UTC()
	p.Phase = phase
	if !p.Valid() {
		log.Print("invalid photography counters")
		return
	}
	data, err := json.Marshal(p.PhotographyProgress)
	if err == nil {
		err = os.WriteFile(p.path+".next", data, 0600)
	}
	if err == nil {
		err = os.Rename(p.path+".next", p.path)
	}
	if err != nil {
		log.Print("photography progress unavailable")
	}
	p.last = time.Now()
}
func (p *tracker) record(attempts int) {
	if p.path == "" {
		return
	}
	p.BatchDone++
	switch {
	case attempts == 0:
		p.Completed++
	case attempts >= 3:
		p.Failed++
	default:
		p.Deferred++
	}
	if time.Since(p.last) >= 3*time.Second {
		p.flush("running")
	}
}

var progressState tracker

func startProgress(queued, limit int) {
	if !photoMode || !localNAS {
		return
	}
	p := &progressState
	p.path = filepath.Join(root, "photography.json")
	p.Available = true
	p.Device = "nas"
	if delegate {
		p.Device = os.Getenv("PHOTO_HELPER")
		if p.Device != "mac" && p.Device != "cuda" {
			p.Device = "cpu"
		}
	}
	p.Total = p.Completed + queued + p.Failed + p.Deferred
	p.BatchSize = min(limit, queued)
	p.flush("running")
}
