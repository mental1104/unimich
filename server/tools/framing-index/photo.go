package main

import (
	"bufio"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"sort"
	"strconv"
	"strings"
)

//go:embed photo.py
var photoSource []byte

//go:embed review.py
var reviewSource []byte

var (
	recipe                        = sha256.Sum256(append(photoSource, reviewSource...))
	recipeHex                     = hex.EncodeToString(recipe[:])
	photoMode, localNAS, delegate bool
	wireOut                       *os.File
	photoInput                    = os.Stdin
)

func handshake(dst io.Writer, src *bufio.Reader) error {
	if _, err := dst.Write(recipe[:]); err != nil {
		return err
	}
	ack, err := src.ReadSlice('\n')
	if err != nil || string(ack) != recipeHex+"\n" {
		return errors.New("photography recipe mismatch or worker unavailable")
	}
	return nil
}

func photoFlags(a *asset) byte {
	var flags byte
	if a.snowConfirmed || a.SeedSnow || a.Snow >= .35 {
		flags |= 1
	}
	if !a.portraitRejected && (a.portraitConfirmed || a.SeedPortrait || a.Portrait >= .35) {
		flags |= 2
	}
	return flags
}

func photoKey(a *asset) string {
	flags := photoFlags(a)
	faces := ""
	if flags&2 != 0 {
		faces = a.faces
	}
	return digest("geometry-v1" + recipeHex + string([]byte{flags}) + faces)[:32]
}

// 新入库优先，已有分析作为过渡结果。失败退避绑定预览、模型版本、分支和可见人脸。
func photoQueue(rows map[string]*asset, now int64) []*asset {
	var queue []*asset
	retry := map[string]bool{}
	done, waiting, failed := 0, 0, 0
	for _, a := range rows {
		key := photoKey(a)
		if a.PhotoKey == key && a.Analysis != "" && a.Review != nil {
			done++
			continue
		}
		if a.PhotoAttemptKey != key {
			if a.Attempts > 0 {
				retry[a.ID] = true
			}
			a.PhotoAttemptKey = key
			a.Next = 0
			a.Attempts = 0
		}
		if a.Attempts >= 3 {
			failed++
			continue
		}
		if a.Next > now {
			waiting++
			continue
		}
		queue = append(queue, a)
	}
	sort.Slice(queue, func(i, j int) bool {
		x, y := queue[i], queue[j]
		// 优先补全近期拍摄的同一场景，避免旧人像结果把同组中的一部分推到队尾。
		if (x.Review == nil) != (y.Review == nil) {
			return x.Review == nil
		}
		if retry[x.ID] != retry[y.ID] {
			return retry[x.ID]
		}
		if x.Stamp != y.Stamp {
			return x.Stamp > y.Stamp
		}
		if (x.Analysis == "") != (y.Analysis == "") {
			return x.Analysis == ""
		}
		if x.Priority != y.Priority {
			return x.Priority
		}
		return x.ID < y.ID
	})
	progressState.Completed, progressState.Deferred, progressState.Failed = done, waiting, failed
	fmt.Printf("photography recipe=%.12s done=%d deferred=%d failed=%d\n", recipeHex, done, waiting, failed)
	return queue
}

func faceBoxes(a *asset, w, h int) []detection {
	var faces []detection
nextBox:
	for _, s := range strings.Split(a.faces, ";") {
		fields := strings.Split(s, ",")
		if len(fields) != 6 {
			continue
		}
		var v [6]float64
		for i, str := range fields {
			n, err := strconv.Atoi(str)
			if err != nil {
				continue nextBox
			}
			v[i] = float64(n)
		}
		if v[0] <= 0 || v[1] <= 0 || math.Abs((v[0]/v[1])/(float64(w)/float64(h))-1) > .015 {
			continue
		}
		box := &bodyBox{X: v[2] / v[0], Y: v[3] / v[1], Width: (v[4] - v[2]) / v[0], Height: (v[5] - v[3]) / v[1]}
		face := detection{Kind: "face", X: box.X + box.Width/2, Y: box.Y + box.Height/2, Confidence: .6, Box: box}
		if box.contains(face) {
			faces = append(faces, face)
		}
	}
	return faces
}

func applyPhoto(a *asset, line []byte) ([]detection, bool) {
	r, ok := readResult(line)
	if !ok || r.Width > 65500 || r.Height > 65500 || r.Width*r.Height > 80000000 {
		return nil, false
	}
	flags := photoFlags(a)
	var base, body, eyes []detection
	unique := map[string]bool{}
	for _, p := range r.Points {
		if p.Box != nil && !p.Box.contains(p) {
			return nil, false
		}
		if p.Kind != "person" && p.Kind != "eye" && unique[p.Kind] {
			return nil, false
		}
		unique[p.Kind] = true
		switch p.Kind {
		case "saliency":
			base = append(base, p)
		case "peak":
			if flags&1 == 0 {
				return nil, false
			}
			base = append(base, p)
		default:
			if flags&2 == 0 {
				return nil, false
			}
			switch p.Kind {
			case "eye":
				eyes = append(eyes, p)
			case "person":
				if p.Box == nil {
					return nil, false
				}
				base = append(base, p)
			default:
				if !isBodyPoint(p.Kind) {
					return nil, false
				}
				body = append(body, p)
			}
		}
	}
	if len(eyes)%2 != 0 {
		return nil, false
	}
	if flags&2 != 0 {
		faces := faceBoxes(a, r.Width, r.Height)
		// 不在多人歧义、遮挡或脸框缺失时凭眼睛猜主体。
		pairs := map[int][]detection{}
		owner := func(p detection) int {
			index := -1
			for i, f := range faces {
				if f.Box.contains(p) {
					if index != -1 {
						return -1
					}
					index = i
				}
			}
			return index
		}
		for i := 0; i < len(eyes); i += 2 {
			if id := owner(eyes[i]); id >= 0 && id == owner(eyes[i+1]) {
				pairs[id] = append(pairs[id], eyes[i:i+2]...)
			}
		}
		for i, f := range faces {
			if len(base) >= 24 {
				break
			}
			base = append(base, f)
			if len(pairs[i]) == 2 && len(base) <= 22 {
				base = append(base, pairs[i]...)
			}
		}
	}
	if base == nil {
		base = []detection{}
	}
	encoded, err := json.Marshal(struct {
		Width  int         `json:"width"`
		Height int         `json:"height"`
		Points []detection `json:"points"`
	}{r.Width, r.Height, base})
	if err != nil {
		return nil, false
	}
	raw := string(encoded)
	if len(body) > 0 {
		r.Points = body
		if raw, ok = mergeBody(raw, r); !ok {
			return nil, false
		}
	}
	final, ok := readResult([]byte(raw))
	if !ok {
		return nil, false
	}
	a.Analysis = raw
	a.PhotoKey = photoKey(a)
	a.PhotoAttemptKey = ""
	a.Next, a.Attempts, a.BodyNext, a.BodyAttempts = 0, 0, 0, 0
	return final.Points, true
}
