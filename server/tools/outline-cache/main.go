// 将已发布的离散详情顺序整理成可选的只读缓存。只复制通过摘要校验的原始字节，不改快照。
package main

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"syscall"

	"github.com/mental1104/immich/server/internal/ports"
	_ "github.com/ncruces/go-sqlite3/driver"
	_ "github.com/ncruces/go-sqlite3/embed"
)

type item struct {
	digest string
	inode  uint64
	raw    []byte
}

func check(err error) {
	if err != nil {
		panic(err)
	}
}
func main() {
	if len(os.Args) != 2 {
		panic("usage: outline-cache /absolute/framing-directory")
	}
	check(os.Chdir(os.Args[1]))
	root, err := os.OpenRoot(".")
	check(err)
	defer root.Close()
	src, err := sql.Open("sqlite3", "file:current.sqlite?mode=ro&immutable=1")
	check(err)
	defer src.Close()
	rows, err := src.Query("SELECT DISTINCT detail FROM reviews WHERE role IN ('single','group') AND json_valid(summary) AND json_array_length(summary,'$.picks')>0")
	check(err)
	var items []item
	for rows.Next() {
		var d string
		check(rows.Scan(&d))
		if _, err := hex.DecodeString(d); err != nil || len(d) != 64 {
			continue
		}
		info, err := root.Lstat(path(d))
		if err != nil || !info.Mode().IsRegular() || info.Size() > ports.PhotoReviewMaxBytes {
			continue
		}
		items = append(items, item{digest: d, inode: info.Sys().(*syscall.Stat_t).Ino})
	}
	check(rows.Err())
	check(rows.Close())
	sort.Slice(items, func(i, j int) bool { return items[i].inode < items[j].inode })
	fmt.Println("candidates", len(items))
	tmp, err := os.CreateTemp(".", ".outline-*.sqlite")
	check(err)
	check(tmp.Close())
	defer os.Remove(tmp.Name())
	db, err := sql.Open("sqlite3", tmp.Name())
	check(err)
	defer db.Close()
	_, err = db.Exec("CREATE TABLE details(digest TEXT PRIMARY KEY, payload BLOB NOT NULL)")
	check(err)
	tx, err := db.Begin()
	check(err)
	defer tx.Rollback()
	put, err := tx.Prepare("INSERT INTO details VALUES(?,?)")
	check(err)
	jobs := make(chan item)
	results := make(chan item, 64)
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			for it := range jobs {
				data, err := root.ReadFile(path(it.digest))
				if err != nil || len(data) > ports.PhotoReviewMaxBytes {
					continue
				}
				hash := sha256.Sum256(data)
				if hex.EncodeToString(hash[:]) != it.digest {
					continue
				}
				it.raw = data
				results <- it
			}
		})
	}
	go func() {
		for _, it := range items {
			jobs <- it
		}
		close(jobs)
		wg.Wait()
		close(results)
	}()
	n := 0
	for it := range results {
		_, err = put.Exec(it.digest, it.raw)
		check(err)
		n++
		if n%5000 == 0 {
			fmt.Println("packed", n)
		}
	}
	check(put.Close())
	check(tx.Commit())
	check(db.Close())
	if n == 0 || n != len(items) {
		panic("incomplete detail cache")
	}
	check(os.Rename(tmp.Name(), "outline-cache-v1.sqlite"))
	fmt.Println("complete", n)
}
func path(d string) string { return filepath.Join("reviews", d[:2], d+".json") }
