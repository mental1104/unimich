package main

import (
	"fmt"
	"math"
	"sort"
	"time"
)

const baseCut = .65

type feedbackSample struct {
	stamp int64
	score float64
	yes   bool
}

// 采用固定 UTC+8 复盘日，切分不受运行主机当前时区影响。
func (s feedbackSample) day() int64 {
	return time.Unix(s.stamp, 0).UTC().Add(8 * time.Hour).Truncate(24 * time.Hour).Unix()
}

// 按整日留出较新的约三分之一，仅用更早的日期选阈值。边界两侧至少相隔十分钟，
// 避免午夜附近的同场连拍分别出现在训练和验证中。
func splitFeedback(samples []feedbackSample) (train, holdout []feedbackSample) {
	if len(samples) == 0 {
		return nil, nil
	}
	sort.Slice(samples, func(i, j int) bool { return samples[i].stamp < samples[j].stamp })
	starts := []int{0}
	for i := 1; i < len(samples); i++ {
		if samples[i].day() != samples[i-1].day() {
			starts = append(starts, i)
		}
	}
	first := starts[len(starts)*2/3]
	last := first
	for last > 0 && samples[first].stamp-samples[last-1].stamp <= 600 {
		last--
	}
	return samples[:last], samples[first:]
}

type feedbackSupport struct{ days, positive, negative, positiveDays, negativeDays int }

func feedbackCounts(samples []feedbackSample) feedbackSupport {
	var n feedbackSupport
	var previous, positive, negative int64
	for _, s := range samples {
		day := s.day()
		if n.days == 0 || day != previous {
			n.days++
			previous = day
		}
		if s.yes {
			if n.positive == 0 || day != positive {
				n.positiveDays++
				positive = day
			}
			n.positive++
		} else {
			if n.negative == 0 || day != negative {
				n.negativeDays++
				negative = day
			}
			n.negative++
		}
	}
	return n
}

func (n feedbackSupport) enough(days int) bool {
	return n.days >= days && min(n.positive, n.negative) >= 2*days && min(n.positiveDays, n.negativeDays) >= days/2
}

type feedbackMetrics struct {
	precision, recall, f1 float64
	gainDays              int
}

// 精确率、召回率按已标注照片计算。另计从误判改为正确的拍摄日，防止一次连拍触发调整。
func measureFeedback(samples []feedbackSample, cut float64) feedbackMetrics {
	var m feedbackMetrics
	var tp, fp, fn int
	var last int64
	for _, s := range samples {
		match := s.score >= cut
		switch {
		case match && s.yes:
			tp++
		case match:
			fp++
		case s.yes:
			fn++
		}
		if match == s.yes && match != (s.score >= baseCut) && (m.gainDays == 0 || last != s.day()) {
			m.gainDays++
			last = s.day()
		}
	}
	m.precision = float64(tp) / float64(max(1, tp+fp))
	m.recall = float64(tp) / float64(max(1, tp+fn))
	m.f1 = float64(2*tp) / float64(max(1, 2*tp+fp+fn))
	return m
}

func (m feedbackMetrics) improves(base feedbackMetrics) bool {
	return m.gainDays >= 2 && m.precision >= base.precision && m.f1 >= base.f1+.02
}

func fitFeedback(topic string, samples []feedbackSample) float64 {
	train, holdout := splitFeedback(samples)
	t, v := feedbackCounts(train), feedbackCounts(holdout)
	fmt.Printf("feedback topic=%s train_days=%d train_positive=%d train_negative=%d holdout_days=%d holdout_positive=%d holdout_negative=%d\n", topic, t.days, t.positive, t.negative, v.days, v.positive, v.negative)
	if !t.enough(8) || !v.enough(4) {
		fmt.Printf("feedback topic=%s status=insufficient\n", topic)
		return baseCut
	}
	// 只在训练样本中选择一个阈值，平分优先小调整。留出集仅作一次验收。
	base := measureFeedback(train, baseCut)
	best, cut := base, baseCut
	for _, candidate := range []float64{.675, .625, .70, .60} {
		m := measureFeedback(train, candidate)
		if m.improves(base) && m.f1 > best.f1 {
			best, cut = m, candidate
		}
	}
	before, after := measureFeedback(holdout, baseCut), measureFeedback(holdout, cut)
	apply := after.improves(before)
	fmt.Printf("feedback topic=%s holdout baseline_precision=%.4f baseline_recall=%.4f baseline_f1=%.4f candidate=%.3f precision=%.4f recall=%.4f f1=%.4f applied=%t\n",
		topic, before.precision, before.recall, before.f1, cut, after.precision, after.recall, after.f1, apply)
	if apply {
		return cut
	}
	return baseCut
}

// 只校准精选线，两侧各自单调。候选集合、原始向量分数和人工标注保持不变。
func calibratedScore(score, cut float64) float64 {
	if cut == baseCut || score <= .35 || score >= 1 {
		return score
	}
	if score < cut {
		return min(math.Nextafter(baseCut, 0), .35+(score-.35)*(baseCut-.35)/(cut-.35))
	}
	return baseCut + (score-cut)*(1-baseCut)/(1-cut)
}

func calibrateFeedback(rows map[string]*asset, labels map[string][2]string) {
	var samples [2][]feedbackSample
	for id, pair := range labels {
		a := rows[id]
		if a == nil || a.Stamp == 0 {
			continue
		}
		for i, label := range pair {
			if label != "yes" && label != "example" && label != "no" {
				continue
			}
			score := [2]float64{a.Snow, a.Portrait}[i]
			if !(score >= 0 && score <= 1) {
				continue
			}
			samples[i] = append(samples[i], feedbackSample{a.Stamp, score, label != "no"})
		}
	}
	snow, portrait := fitFeedback("snow", samples[0]), fitFeedback("portrait", samples[1])
	if snow == baseCut && portrait == baseCut {
		return
	}
	for _, a := range rows {
		a.Snow = calibratedScore(a.Snow, snow)
		a.Portrait = calibratedScore(a.Portrait, portrait)
	}
}

// 人工落点只作对照。分别报告每种目标的第一个候选，不能挑距人工点最近的一只眼来提高成绩。
func correctionErrors(a *asset) map[string]float64 {
	if a.manual == nil {
		return nil
	}
	r, ok := readResult([]byte(a.Analysis))
	if !ok {
		return nil
	}
	out := map[string]float64{}
	w, h := float64(r.Width), float64(r.Height)
	for _, p := range r.Points {
		if p.Kind == "peak" && a.Snow < .35 && !a.snowConfirmed {
			continue
		}
		if _, exists := out[p.Kind]; exists {
			continue
		}
		out[p.Kind] = math.Hypot(w*(p.X-a.manual[0]), h*(p.Y-a.manual[1])) / math.Hypot(w, h)
	}
	return out
}

func measureCorrections(rows map[string]*asset) {
	distances := map[string][]float64{}
	for _, a := range rows {
		for kind, d := range correctionErrors(a) {
			distances[kind] = append(distances[kind], d)
		}
	}
	for _, kind := range keys(distances) {
		values := distances[kind]
		if len(values) < 5 {
			continue
		}
		sort.Float64s(values)
		fmt.Printf("manual comparison kind=%s n=%d median_diagonal=%.4f p90_diagonal=%.4f\n", kind, len(values), values[len(values)/2], values[(len(values)*9-1)/10])
	}
}
