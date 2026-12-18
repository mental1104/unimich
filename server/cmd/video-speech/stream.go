package main

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"io"
	"log"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// SSH 双向流只携带序号、音频和识别结果。Windows 不需要数据库凭据或资产路径。
type header struct{ Seq, Size uint32 }
type reply struct {
	Seq    uint32
	Result result
}

const maxWave = 512 << 20
const window = 6

func sendWave(w io.Writer, path string, seq uint32) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	if info.Size() <= 44 || info.Size() > maxWave {
		return invalid
	}
	if err = binary.Write(w, binary.LittleEndian, header{seq, uint32(info.Size())}); err != nil {
		return err
	}
	_, err = io.CopyN(w, f, info.Size())
	return err
}

func prepare(ctx context.Context, a asset, seq uint32) (bool, error) {
	dir, err := os.MkdirTemp("", "speech-")
	if err != nil {
		return false, err
	}
	defer os.RemoveAll(dir)
	found, err := audio(ctx, a.path, dir)
	if err != nil {
		return false, badAudio
	}
	if !found {
		return false, nil
	}
	return true, sendWave(os.Stdout, filepath.Join(dir, "audio.wav"), seq)
}

type pendingJob struct {
	a     asset
	start time.Time
}

func accept(pending map[uint32]pendingJob, msg reply) (pendingJob, error) {
	job, ok := pending[msg.Seq]
	if !ok {
		return pendingJob{}, invalid
	}
	if _, err := validateGPU(msg.Result); err != nil {
		return pendingJob{}, err
	}
	delete(pending, msg.Seq)
	return job, nil
}

// 取页时冻结在途集合，处理本页期间即使旧结果返回，也不能再次投递同一版本。
func available(all []asset, pending map[uint32]pendingJob) []asset {
	busy := make(map[string]bool, len(pending))
	for _, j := range pending {
		busy[j.a.key] = true
	}
	var jobs []asset
	for _, a := range all {
		if !a.incremental && a.state == "" && !busy[a.key] && ready(a.key) {
			jobs = append(jobs, a)
			busy[a.key] = true
		}
	}
	return jobs
}

func stream(ctx context.Context, limit int) error {
	// 独立读取，避免大段字幕回传和发送下一条音频相互阻塞。
	replies := make(chan reply, window)
	go func() {
		defer close(replies)
		dec := json.NewDecoder(os.Stdin)
		for {
			var msg reply
			if dec.Decode(&msg) != nil {
				return
			}
			select {
			case replies <- msg:
			case <-ctx.Done():
				return
			}
		}
	}()
	pending := make(map[uint32]pendingJob)
	receive := func() error {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case msg, ok := <-replies:
			if !ok {
				return io.ErrUnexpectedEOF
			}
			job, err := accept(pending, msg)
			if err != nil {
				return err
			}
			return finish(ctx, job.a, msg.Result, nil, false, job.start)
		}
	}
	var seq uint32
	for limit > 0 {
		all, err := inventory(ctx, true)
		if err != nil {
			return err
		}
		jobs := available(all, pending)
		if len(jobs) == 0 {
			break
		}
		for _, a := range jobs {
			if limit == 0 {
				break
			}
			if len(pending) >= window {
				if err := receive(); err != nil {
					return err
				}
			}
			if err := ctx.Err(); err != nil {
				return err
			}
			start := time.Now()
			limit--
			task, cancel := context.WithTimeout(ctx, 4*time.Hour)
			sent, err := prepare(task, a, seq+1)
			cancel()
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if err != nil && err != badAudio {
				return err
			}
			if !sent {
				if err = finish(ctx, a, result{State: "noAudio"}, err, false, start); err != nil {
					return err
				}
			} else {
				seq++
				pending[seq] = pendingJob{a, start}
			}
		}
	}
	for len(pending) > 0 {
		if err := receive(); err != nil {
			return err
		}
	}
	return nil
}

func receiveWave(r io.Reader, path string, seq uint32) error {
	var h header
	if err := binary.Read(r, binary.LittleEndian, &h); err != nil {
		return err
	}
	if h.Seq != seq || h.Size <= 44 || h.Size > maxWave {
		return invalid
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	_, err = io.CopyN(f, r, int64(h.Size))
	closeErr := f.Close()
	if err == io.EOF {
		return io.ErrUnexpectedEOF
	}
	if err != nil {
		return err
	}
	return closeErr
}

func serve(ctx context.Context, n int) error {
	if n < 1 || n > window {
		return invalid
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if err = os.Setenv("PATH", filepath.Dir(exe)+";"+os.Getenv("PATH")); err != nil {
		return err
	}
	return dispatch(ctx, n, os.Stdin, os.Stdout, recognize)
}

func dispatch(ctx context.Context, n int, input io.Reader, output io.Writer, infer func(context.Context, string, string, bool) (result, error)) error {
	slots := make(chan struct{}, n)
	var wg sync.WaitGroup
	defer wg.Wait()
	var mu sync.Mutex
	enc := json.NewEncoder(output)
	var failure error
	for seq := uint32(1); ; seq++ {
		slots <- struct{}{}
		mu.Lock()
		err := failure
		mu.Unlock()
		if err != nil {
			return err
		}
		dir, err := os.MkdirTemp("", "speech-")
		if err != nil {
			return err
		}
		if err = receiveWave(input, filepath.Join(dir, "audio.wav"), seq); err != nil {
			os.RemoveAll(dir)
			if err == io.EOF {
				wg.Wait()
				return failure
			}
			return err
		}
		wg.Add(1)
		go func(id uint32) {
			defer wg.Done()
			defer func() { <-slots }()
			defer os.RemoveAll(dir)
			task, cancel := context.WithTimeout(ctx, 4*time.Hour)
			defer cancel()
			r, err := infer(task, dir, "models", true)
			r.Device = "cuda"
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				failure = err
				log.Printf("inference failed seq=%d", id)
				r = result{}
			}
			// 失败也要唤醒等待这一序号的 NAS，不能把后续结果错位写入。
			if err := enc.Encode(reply{id, r}); err != nil {
				failure = err
			}
		}(seq)
	}
}
