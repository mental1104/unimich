package backup

import (
	"bytes"
	"fmt"
	"io"
	"os/exec"
	"sync"
	"time"
)

// boundedErrorBuffer 只保留有限子进程 stderr 供已认证维护错误，不把 SQL/stdout 或连接环境写日志。
type boundedErrorBuffer struct {
	data      bytes.Buffer
	truncated bool
}

// Write 消费全部 p，最多保存 2MiB；返回原长度，避免 stderr 背压或无界内存。
func (b *boundedErrorBuffer) Write(p []byte) (int, error) {
	length := len(p)
	remaining := 2*1024*1024 - b.data.Len()
	if len(p) > remaining {
		p = p[:remaining]
		b.truncated = true
	}
	_, _ = b.data.Write(p)
	return length, nil
}

// commandError 将 bin 的真实非零退出和有限 stderr 转为原进程错误形状；不包含 argv、PGPASSWORD 或整份环境。
func commandError(bin string, err error, stderr *boundedErrorBuffer) error {
	if exit, ok := err.(*exec.ExitError); ok {
		return fmt.Errorf("%s non-zero exit code (%d)\n%s", bin, exit.ExitCode(), stderr.data.String())
	}
	return err
}

// ownerReader 逐字节保留原 OWNER TO 替换器：首次 FROM stdin 后不再改 COPY 数据，状态跨读取块保持。
type ownerReader struct {
	source                            io.Reader
	owner                             []byte
	pending                           []byte
	terminal                          error
	replacing                         bool
	ownerIndex, matchOwner, matchData int
	data                              bool
}

// newOwnerReader 借用 source 并使用已引用 owner 标识，不关闭输入；保留源短旧名补齐及长旧名剩余字节语义。
func newOwnerReader(source io.Reader, owner string) io.Reader {
	return &ownerReader{source: source, owner: []byte(owner)}
}

// Read 把处理后的字节交给 p；扩展后的剩余输出保留到下一次读取，输入错误在已产生字节发送完后传播。
func (r *ownerReader) Read(p []byte) (int, error) {
	for len(r.pending) == 0 && r.terminal == nil {
		buffer := make([]byte, 32768)
		n, e := r.source.Read(buffer)
		r.terminal = e
		if r.data {
			r.pending = buffer[:n]
			continue
		}
		out := make([]byte, 0, n+len(r.owner))
		for _, original := range buffer[:n] {
			if r.data {
				out = append(out, original)
				continue
			}
			value := original
			if r.replacing {
				if value == ';' {
					out = append(out, r.owner[r.ownerIndex:]...)
					r.ownerIndex = len(r.owner)
				} else {
					value = r.owner[r.ownerIndex]
					r.ownerIndex++
				}
				if r.ownerIndex == len(r.owner) {
					r.replacing = false
				}
			}
			out = append(out, value)
			marker := []byte("OWNER TO ")
			if value == marker[r.matchOwner] {
				r.matchOwner++
			} else {
				r.matchOwner = 0
			}
			if r.matchOwner == len(marker) {
				r.matchOwner = 0
				r.replacing = true
				r.ownerIndex = 0
			}
			dataMarker := []byte("FROM stdin")
			if value == dataMarker[r.matchData] {
				r.matchData++
			} else {
				r.matchData = 0
			}
			if r.matchData == len(dataMarker) {
				r.data = true
			}
		}
		r.pending = out
	}
	if len(r.pending) > 0 {
		n := copy(p, r.pending)
		r.pending = r.pending[n:]
		return n, nil
	}
	return 0, r.terminal
}

// sqlProgress 拥有原输入/输出行计数及 COPY 状态；stdout 仅计换行，不保存 SQL 文本。
type sqlProgress struct {
	source          io.Reader
	mu              sync.Mutex
	sent, processed int64
	readingData     bool
	sequence        int
	last            byte
	hasLast         bool
	finished        bool
	started         time.Time
}

// newSQLProgress 为 source 创建独立采样器，不关闭或复制输入。
func newSQLProgress(source io.Reader) *sqlProgress {
	return &sqlProgress{source: source, started: time.Now()}
}

// progressReader 将实际输入流的推进交回所属 tap，不持有额外 goroutine。
type progressReader struct{ tap *sqlProgress }

// reader 返回由 p 计数的借用输入读取器。
func (p *sqlProgress) reader() io.Reader { return progressReader{p} }

// Read 从 p 的真实输入读取到 buffer，并按原 COPY 标记/空行规则累积已发送语句行；EOF 标记输入已结束。
func (p progressReader) Read(buffer []byte) (int, error) {
	n, e := p.tap.source.Read(buffer)
	tap := p.tap
	tap.mu.Lock()
	defer tap.mu.Unlock()
	for _, value := range buffer[:n] {
		if !tap.readingData && value == '\n' && (!tap.hasLast || tap.last != '\n') {
			tap.sent++
		}
		tap.last = value
		tap.hasLast = true
		sequence := []byte("FROM stdin")
		if tap.readingData {
			sequence = []byte("\\.")
		}
		if value == sequence[tap.sequence] {
			tap.sequence++
		} else {
			tap.sequence = 0
		}
		if tap.sequence == len(sequence) {
			tap.sequence = 0
			tap.readingData = !tap.readingData
		}
	}
	if e == io.EOF {
		tap.finished = true
	}
	return n, e
}

// Write 消费 psql 的真实 stdout，仅累加换行数；不把 echo-all 的数据库内容保存或输出。
func (p *sqlProgress) Write(buffer []byte) (int, error) {
	p.mu.Lock()
	p.processed += int64(bytes.Count(buffer, []byte{'\n'}))
	p.mu.Unlock()
	return len(buffer), nil
}

// fraction 返回原耗时/行数分数；输入未完成时最多 0.3，完成后最多 1，不把进度当业务成功。
func (p *sqlProgress) fraction() float64 {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.finished {
		if p.sent == 0 {
			return 0
		}
		return min(1, float64(p.processed)/float64(p.sent))
	}
	return min(0.3, 0.1+time.Since(p.started).Seconds()/10)
}
