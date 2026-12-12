package postgres

import (
	"bytes"
	"context"
	"encoding/binary"
	"github.com/mental1104/immich/server/internal/adapters/postgres/sqlcgen"
	"github.com/mental1104/immich/server/internal/history"
	"image/jpeg"
	"io"
	"math"
	"os"
)

// 仅解码已生成的未编辑 JPEG 预览，不读原片。分块颜色与水平梯度同时验证，低纹理保留人工比较。
type photoGrid [16][16][3]float64

func previewGrid(ctx context.Context, file string) (photoGrid, float64, bool) {
	var grid photoGrid
	f, e := os.Open(file)
	if e != nil {
		return grid, 0, false
	}
	defer f.Close()
	return decodeGrid(ctx, f)
}
func decodeGrid(ctx context.Context, f io.ReadSeeker) (photoGrid, float64, bool) {
	var grid photoGrid
	cfg, e := jpeg.DecodeConfig(f)
	if e != nil || cfg.Width < 64 || cfg.Height < 64 || int64(cfg.Width)*int64(cfg.Height) > 12000000 {
		return grid, 0, false
	}
	if _, e = f.Seek(0, 0); e != nil {
		return grid, 0, false
	}
	im, e := jpeg.Decode(io.LimitReader(f, 16<<20))
	if e != nil || ctx.Err() != nil {
		return grid, 0, false
	}
	for y := range 128 {
		for x := range 128 {
			r, g, b, _ := im.At((2*x+1)*cfg.Width/256, (2*y+1)*cfg.Height/256).RGBA()
			c := &grid[y/8][x/8]
			for i, v := range [3]uint32{r, g, b} {
				c[i] += float64(v) / (257 * 64)
			}
		}
	}
	return grid, float64(cfg.Width) / float64(cfg.Height), true
}
func visuallySame(a, b photoGrid) bool {
	edges, reverse := 0, 0
	var sum, worst float64
	for y := range a {
		for x := range a[y] {
			for c := range 3 {
				diff := math.Abs(a[y][x][c] - b[y][x][c])
				sum += diff
				worst = math.Max(diff, worst)
			}
			if x > 0 {
				da, db := a[y][x][1]-a[y][x-1][1], b[y][x][1]-b[y][x-1][1]
				if math.Abs(da) > 8 || math.Abs(db) > 8 {
					edges++
					if da*db <= 0 {
						reverse++
					}
				}
			}
		}
	}
	return edges >= 24 && reverse <= 2 && sum/(16*16*3) <= 3 && worst <= 16
}
func verifyPreviews(ctx context.Context, q *sqlcgen.Queries, ids []string) (bool, error) {
	files, e := q.PhotoPairPreviews(ctx, ids)
	if e != nil || len(files) != 2 || files[0].AssetId == files[1].AssetId {
		return false, e
	}
	if id := history.ID(ctx); id != "" {
		var grids [2]photoGrid
		var ratios [2]float64
		for i, file := range files {
			response := history.Try(ctx, id, history.Preview, func() ([]byte, error) { return history.File(file.Path) }, 16384)
			if len(response) == 0 {
				break
			}
			r := bytes.NewReader(response)
			if binary.Read(r, binary.BigEndian, &ratios[i]) != nil || binary.Read(r, binary.BigEndian, &grids[i]) != nil || r.Len() != 0 {
				break
			}
			if i == 1 {
				return math.Abs(ratios[1]/ratios[0]-1) < 0.01 && visuallySame(grids[0], grids[1]), ctx.Err()
			}
		}
	}
	a, ratio, ok := previewGrid(ctx, files[0].Path)
	if !ok {
		return false, ctx.Err()
	}
	b, r, ok := previewGrid(ctx, files[1].Path)
	return ok && math.Abs(r/ratio-1) < 0.01 && visuallySame(a, b), ctx.Err()
}

func HistoryGrid(ctx context.Context, p []byte) []byte {
	g, r, ok := decodeGrid(ctx, bytes.NewReader(p))
	if !ok {
		return nil
	}
	var b bytes.Buffer
	if binary.Write(&b, binary.BigEndian, r) != nil || binary.Write(&b, binary.BigEndian, g) != nil {
		return nil
	}
	return b.Bytes()
}
