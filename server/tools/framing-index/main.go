package main

import (
	"bufio"
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"strings"
	"syscall"
	"time"
)

func save(st state) error {
	f, e := os.OpenFile("state.next", os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0600)
	if e != nil {
		return e
	}
	e = writeCheckpoint(f, st)
	if err := f.Close(); e == nil {
		e = err
	}
	if e != nil {
		return e
	}
	return os.Rename("state.next", "state.gob")
}

var prefetch bool

func main() {
	syscall.Umask(0077)
	limit := flag.Int("limit", 0, "maximum frames")
	export := flag.Bool("export", false, "write an index in the state directory")
	publish := flag.Bool("publish", false, "publish a verified index to NAS")
	workers := flag.Int("workers", 1, "number of local Vision workers")
	vision := flag.String("vision", "../framing-vision", "vision CLI")
	bodyLimit := flag.Int("body-limit", 0, "maximum additional single-person frames")
	bodyVision := flag.String("body-vision", "", "body Vision CLI (defaults to -vision)")
	flag.BoolVar(&localNAS, "nas-local", false, "run on the NAS host")
	flag.BoolVar(&photoMode, "photography", false, "versioned photography DAG")
	flag.BoolVar(&delegate, "delegate", false, "authenticated helper via stdin/stdout")
	flag.BoolVar(&prefetch, "prefetch", false, "pipeline frames to ordered helper")
	flag.Parse()
	if prefetch && !delegate {
		log.Fatal("prefetch requires delegate")
	}
	if delegate {
		if !photoMode || !localNAS || *workers != 1 {
			log.Fatal("delegate requires single NAS coordinator")
		}
		wireOut = os.Stdout
		os.Stdout = os.Stderr
	}
	if photoMode && (*bodyLimit != 0 || *workers != 1 || *limit < 1) {
		log.Fatal("photography requires one worker, positive limit and no legacy pass")
	}
	if *publish && (!photoMode || !localNAS) {
		log.Fatal("publishing requires the photography DAG")
	}
	if *bodyVision == "" {
		*bodyVision = *vision
	}
	if *bodyLimit < 0 {
		log.Fatal("invalid body limit")
	}
	lock, err := os.OpenFile("index.lock", os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		log.Fatal(err)
	}
	defer lock.Close()
	if err = syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		log.Fatal("index already locked")
	}
	data, err := os.ReadFile("owner")
	if err != nil {
		log.Fatal(err)
	}
	owner := strings.TrimSpace(string(data))
	var prev state
	if f, e := os.Open("state.gob"); e == nil {
		err = readCheckpoint(f, &prev)
		f.Close()
		if err != nil {
			log.Fatal(err)
		}
	} else if !os.IsNotExist(e) {
		log.Fatal(e)
	}
	if prev.Owner != "" && prev.Owner != owner {
		log.Fatal("state owner mismatch")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Hour)
	defer cancel()
	result, err := syncCatalog(ctx, owner, prev)
	if err != nil {
		log.Fatal(err)
	}
	if !photoMode {
		if err = save(result); err != nil {
			log.Fatal(err)
		}
	}
	summarize(result.Rows)
	var queue []*asset
	if photoMode {
		queue = photoQueue(result.Rows, time.Now().Unix())
		if *publish {
			*limit = reviewBatchLimit(result.Rows, *limit)
		}
	} else {
		queue = candidates(result.Rows)
	}
	// 仅移除不再符合条件的照片时，没有推理批次代为保存检查点。
	if photoMode && len(queue) == 0 && len(result.Rows) != len(prev.Rows) {
		if err = save(result); err != nil {
			log.Fatal(err)
		}
	}
	if *publish {
		startProgress(len(queue), *limit)
	}
	fmt.Printf("queue=%d\n", len(queue))
	if *limit > 0 {
		if err = enrich(ctx, *vision, queue[:min(*limit, len(queue))], *workers, false, func() error { return save(result) }); err != nil {
			progressState.flush("error")
			log.Fatal(err)
		}
	}
	if *bodyLimit > 0 {
		bodies := bodyCandidates(result.Rows)
		fmt.Printf("body queue=%d\n", len(bodies))
		if len(bodies) > 0 {
			if err = checkBodyCLI(ctx, *bodyVision); err != nil {
				log.Fatal(err)
			}
			if err = enrich(ctx, *bodyVision, bodies[:min(*bodyLimit, len(bodies))], *workers, true, func() error { return save(result) }); err != nil {
				log.Fatal(err)
			}
		}
	}
	if delegate && len(queue) == 0 {
		if err = handshake(wireOut, bufio.NewReader(photoInput)); err != nil {
			log.Fatal(err)
		}
	}
	measureCorrections(result.Rows)
	if *export || *publish {
		progressState.flush("publishing")
		if err = snapshot(ctx, result, *export, *publish); err != nil {
			progressState.flush("error")
			log.Fatal(err)
		}
	}
	progressState.flush("idle")
	fmt.Println("index ready")
}
