// Package history 只借用现有任务的计算步骤。队列、文件发布与事务始终由原 worker 持有。
package history

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const socket = "/tmp/unimich-history/worker.sock"
const MaxFile = 16 << 20
const MaxPacket = MaxFile + 1<<20

type Op byte

const (
	Pair Op = iota + 1
	Preview
	ReadDate
	WriteDate
	AuditDate
	VideoDate
)

type key struct{}

func WithID(ctx context.Context, id string) context.Context { return context.WithValue(ctx, key{}, id) }
func ID(ctx context.Context) string                         { id, _ := ctx.Value(key{}).(string); return id }

// 每帧独立校验长度，断线丢弃整条流，绝不复用半个响应。
func Send(w io.Writer, p []byte) error {
	if len(p) > MaxPacket {
		return errors.New("oversize history frame")
	}
	if err := binary.Write(w, binary.BigEndian, uint32(len(p))); err != nil {
		return err
	}
	n, err := w.Write(p)
	if err == nil && n != len(p) {
		return io.ErrShortWrite
	}
	return err
}
func Receive(r io.Reader, limit int) ([]byte, error) {
	var n uint32
	if err := binary.Read(r, binary.BigEndian, &n); err != nil {
		return nil, err
	}
	if int64(n) > int64(limit) {
		return nil, errors.New("oversize history response")
	}
	p := make([]byte, n)
	_, err := io.ReadFull(r, p)
	return p, err
}

// 接入只允许同容器内经 docker exec 启动的中继，不开放 TCP 端口。
func Bridge() error {
	c, err := net.Dial("unix", socket)
	if err != nil {
		return err
	}
	defer c.Close()
	go func() { io.Copy(c, os.Stdin); c.Close() }()
	_, err = io.Copy(os.Stdout, c)
	return err
}

type peer struct {
	net.Conn
	manifest map[[32]byte]byte
	release  chan bool
}

var pool = make(chan *peer)
var slots = make(chan struct{}, 12)

func Listen(ctx context.Context) error {
	if err := os.Mkdir("/tmp/unimich-history", 0700); err != nil && !os.IsExist(err) {
		return err
	}
	info, err := os.Lstat("/tmp/unimich-history")
	if err != nil || !info.IsDir() || info.Mode().Perm() != 0700 {
		return errors.New("invalid history socket directory")
	}
	if err = os.Remove(socket); err != nil && !os.IsNotExist(err) {
		return err
	}
	l, err := net.Listen("unix", socket)
	if err != nil {
		return err
	}
	go func() { <-ctx.Done(); l.Close() }()
	go func() {
		for {
			c, e := l.Accept()
			if e != nil {
				return
			}
			select {
			case slots <- struct{}{}:
				go func() { defer func() { <-slots }(); register(c) }()
			default:
				c.Close()
			}
		}
	}()
	return nil
}
func register(c net.Conn) {
	c.SetDeadline(time.Now().Add(15 * time.Second))
	p, err := Receive(c, 8<<20)
	if err != nil || len(p) < 34 || p[0] != 1 || (len(p)-1)%33 != 0 {
		c.Close()
		return
	}
	m := make(map[[32]byte]byte, (len(p)-1)/33)
	for p = p[1:]; len(p) > 0; p = p[33:] {
		m[[32]byte(p[1:33])] |= p[0]
	}
	defer c.Close()
	conn := &peer{c, m, make(chan bool)}
	ticker := time.NewTicker(20 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case pool <- conn:
			if !<-conn.release {
				return
			}
		case <-ticker.C:
			c.SetDeadline(time.Now().Add(5 * time.Second))
			if _, err := c.Write([]byte{0}); err != nil {
				return
			}
			var pong [1]byte
			if _, err := io.ReadFull(c, pong[:]); err != nil || pong[0] != 0 {
				return
			}
		}
	}
}

// 不等待可用槽位。未在启动快照中的 ID 连名称和文件内容也不发送。
func Try(ctx context.Context, id string, op Op, makePayload func() ([]byte, error), limit int) []byte {
	if id == "" || ctx.Err() != nil {
		return nil
	}
	var c *peer
	select {
	case c = <-pool:
	default:
		return nil
	}
	keep := true
	defer func() { c.release <- keep }()
	mask := byte(1)
	if op == ReadDate || op == WriteDate {
		mask = 2
	}
	if op == VideoDate {
		mask = 8
	}
	if op == AuditDate {
		mask = 4
	}
	if c.manifest[sha256.Sum256([]byte(id))]&mask == 0 {
		return nil
	}
	p, err := makePayload()
	if err != nil || len(p) > MaxPacket || ctx.Err() != nil {
		return nil
	}
	keep = false
	c.SetDeadline(time.Now().Add(15 * time.Second))
	stop := context.AfterFunc(ctx, func() { c.Close() })
	defer stop()
	if _, err = c.Write([]byte{byte(op)}); err != nil {
		return nil
	}
	if Send(c, p) != nil {
		return nil
	}
	out, e := Receive(c, limit)
	if e != nil || !stop() {
		return nil
	}
	keep = true
	return out
}

func File(path string) ([]byte, error) {
	f, e := os.Open(path)
	if e != nil {
		return nil, e
	}
	defer f.Close()
	s, e := f.Stat()
	if e != nil || !s.Mode().IsRegular() || s.Size() > MaxFile {
		return nil, errors.New("invalid history input")
	}
	b, e := io.ReadAll(io.LimitReader(f, MaxFile+1))
	if e != nil || int64(len(b)) != s.Size() {
		return nil, errors.New("history file changed")
	}
	return b, nil
}

func ImagePath(path string) bool {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".jpg", ".jpeg", ".png":
		return true
	}
	return false
}

type Header struct {
	Ext    string
	Values []string
}

func Image(path string, values []string) ([]byte, error) {
	b, err := File(path)
	if err != nil {
		return nil, err
	}
	header, err := json.Marshal(Header{strings.ToLower(filepath.Ext(path)), values})
	if err != nil {
		return nil, err
	}
	return append(append(header, '\n'), b...), nil
}

const PreserveXMP = "preserve-original-xmp"

// AuditPrefix 只发送有界的文件头，不发送原路径。缺失不能由截断的头部判定。
const AuditPrefix = 512 << 10

func Prefix(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() == 0 {
		return nil, errors.New("invalid audit input")
	}
	return io.ReadAll(io.LimitReader(f, AuditPrefix))
}
