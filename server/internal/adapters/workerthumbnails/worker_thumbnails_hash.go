// ThumbHash编码改编自thumbhash@0.1.1 rgbaToThumbHash，Copyright (c) 2023 Evan Wallace，MIT。
// 来源：https://github.com/evanw/thumbhash；完整许可保留在runtime/notices/worker-thumbnails/THUMBHASH-LICENSE。
package workerthumbnails

import (
	"errors"
	"math"
)

// hashChannel 是原DCT的直流值、归一化交流项及振幅，保持JS浮点操作次序用于逐字节对照。
type hashChannel struct {
	dc, scale float64
	ac        []float64
}

// encodeHashChannel 对width*height的只读channel计算三角DCT，不修改输入；nx/ny为原固定频率维数。
func encodeHashChannel(channel []float64, width, height, nx, ny int) hashChannel {
	result := hashChannel{}
	fx := make([]float64, width)
	for cy := 0; cy < ny; cy++ {
		for cx := 0; cx*ny < nx*(ny-cy); cx++ {
			value := 0.0
			for x := 0; x < width; x++ {
				fx[x] = math.Cos(math.Pi / float64(width) * float64(cx) * (float64(x) + 0.5))
			}
			for y := 0; y < height; y++ {
				fy := math.Cos(math.Pi / float64(height) * float64(cy) * (float64(y) + 0.5))
				for x := 0; x < width; x++ {
					value += channel[x+y*width] * fx[x] * fy
				}
			}
			value /= float64(width * height)
			if cx != 0 || cy != 0 {
				result.ac = append(result.ac, value)
				result.scale = math.Max(result.scale, math.Abs(value))
			} else {
				result.dc = value
			}
		}
	}
	if result.scale != 0 {
		for i, value := range result.ac {
			result.ac[i] = 0.5 + 0.5/result.scale*value
		}
	}
	return result
}

// workerHashRound 保留原Math.round的向正无穷取中点规则，不以Go的远离零舍入替代。
func workerHashRound(value float64) int { return int(math.Floor(value + 0.5)) }

// rgbaThumbHash 对真实RGBA编码原ThumbHash，尺寸1..100且长度完整；rgba只读，结果归调用者独占。
// 内部尺寸检查避免损坏原生协议越界，不把模型/资产数据带入错误文本。
func rgbaThumbHash(width, height int, rgba []byte) ([]byte, error) {
	if width < 1 || height < 1 || width > 100 || height > 100 || len(rgba) != width*height*4 {
		return nil, errors.New("invalid thumbnail hash RGBA dimensions")
	}
	avgR, avgG, avgB, avgA := 0.0, 0.0, 0.0, 0.0
	for i := 0; i < len(rgba); i += 4 {
		alpha := float64(rgba[i+3]) / 255
		avgR += alpha / 255 * float64(rgba[i])
		avgG += alpha / 255 * float64(rgba[i+1])
		avgB += alpha / 255 * float64(rgba[i+2])
		avgA += alpha
	}
	if avgA != 0 {
		avgR /= avgA
		avgG /= avgA
		avgB /= avgA
	}
	hasAlpha := avgA < float64(width*height)
	limit := 7
	if hasAlpha {
		limit = 5
	}
	lx := max(1, workerHashRound(float64(limit*width)/float64(max(width, height))))
	ly := max(1, workerHashRound(float64(limit*height)/float64(max(width, height))))
	l, p, q, a := make([]float64, width*height), make([]float64, width*height), make([]float64, width*height), make([]float64, width*height)
	for i, j := 0, 0; i < width*height; i, j = i+1, j+4 {
		alpha := float64(rgba[j+3]) / 255
		r := avgR*(1-alpha) + alpha/255*float64(rgba[j])
		g := avgG*(1-alpha) + alpha/255*float64(rgba[j+1])
		b := avgB*(1-alpha) + alpha/255*float64(rgba[j+2])
		l[i] = (r + g + b) / 3
		p[i] = (r+g)/2 - b
		q[i] = r - g
		a[i] = alpha
	}
	lc := encodeHashChannel(l, width, height, max(3, lx), max(3, ly))
	pc := encodeHashChannel(p, width, height, 3, 3)
	qc := encodeHashChannel(q, width, height, 3, 3)
	ac := hashChannel{}
	if hasAlpha {
		ac = encodeHashChannel(a, width, height, 5, 5)
	}
	landscape := width > height
	header24 := workerHashRound(63*lc.dc) | (workerHashRound(31.5+31.5*pc.dc) << 6) | (workerHashRound(31.5+31.5*qc.dc) << 12) | (workerHashRound(31*lc.scale) << 18)
	if hasAlpha {
		header24 |= 1 << 23
	}
	minor := lx
	if landscape {
		minor = ly
	}
	header16 := minor | (workerHashRound(63*pc.scale) << 3) | (workerHashRound(63*qc.scale) << 9)
	if landscape {
		header16 |= 1 << 15
	}
	result := []byte{byte(header24), byte(header24 >> 8), byte(header24 >> 16), byte(header16), byte(header16 >> 8)}
	if hasAlpha {
		result = append(result, byte(workerHashRound(15*ac.dc)|(workerHashRound(15*ac.scale)<<4)))
	}
	start := len(result)
	channels := []hashChannel{lc, pc, qc}
	if hasAlpha {
		channels = append(channels, ac)
	}
	index := 0
	for _, channel := range channels {
		for _, value := range channel.ac {
			offset := start + index/2
			for len(result) <= offset {
				result = append(result, 0)
			}
			result[offset] |= byte(workerHashRound(15*value) << ((index & 1) * 4))
			index++
		}
	}
	return result, nil
}
