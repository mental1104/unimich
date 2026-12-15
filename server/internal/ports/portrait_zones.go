package ports

import (
	"math"
	"strconv"
)

const GuideTolerance = .05

// 站位沿用肩髋中轴或点景中心。头部高度只参与原来的头部复盘。
func (g *PortraitGuide) Zones() []string {
	x, y := g.Target.X, g.Target.Y
	if g.Axis != nil && !g.Point {
		y = (g.Axis.From.Y + g.Axis.To.Y) / 2
	}
	cell := func(n int) string {
		return strconv.Itoa(min(n-1, max(0, int(y*float64(n))))*n + min(n-1, max(0, int(x*float64(n)))))
	}
	zones := []string{"grid" + cell(3), "heat" + cell(10)}
	switch {
	case x < .2:
		zones = append(zones, "farLeft")
	case x > .8:
		zones = append(zones, "farRight")
	}
	for i, a := range []float64{.38196601125, .61803398875} {
		if math.Abs(x-a) <= GuideTolerance {
			zones = append(zones, "gold"+strconv.Itoa(i))
			for j, b := range []float64{.38196601125, .61803398875} {
				if math.Abs(y-b) <= GuideTolerance {
					zones = append(zones, "cross"+strconv.Itoa(j*2+i))
				}
			}
		}
	}
	return zones
}
