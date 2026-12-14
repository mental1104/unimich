package main

import (
	"context"
	"encoding/gob"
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
	e = gob.NewEncoder(f).Encode(st)
	if err := f.Close(); e == nil {
		e = err
	}
	if e != nil {
		return e
	}
	return os.Rename("state.next", "state.gob")
}
func main() {
	syscall.Umask(0077)
	limit := flag.Int("limit", 0, "maximum frames")
	export := flag.Bool("export", false, "write an index in the state directory")
	publish := flag.Bool("publish", false, "publish a verified index to NAS")
	workers := flag.Int("workers", 1, "number of local Vision workers")
	vision := flag.String("vision", "../framing-vision", "vision CLI")
	flag.Parse()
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
		err = gob.NewDecoder(f).Decode(&prev)
		f.Close()
		if err != nil {
			log.Fatal(err)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Hour)
	defer cancel()
	result, err := syncCatalog(ctx, owner, prev)
	if err != nil {
		log.Fatal(err)
	}
	if err = save(result); err != nil {
		log.Fatal(err)
	}
	summarize(result.Rows)
	queue := candidates(result.Rows)
	fmt.Printf("queue=%d\n", len(queue))
	if *limit > 0 {
		if err = enrich(ctx, *vision, queue[:min(*limit, len(queue))], *workers, func() error { return save(result) }); err != nil {
			log.Fatal(err)
		}
	}
	measureCorrections(result.Rows)
	if *export || *publish {
		if err = snapshot(ctx, result, *export, *publish); err != nil {
			log.Fatal(err)
		}
	}
	fmt.Println("index ready")
}
