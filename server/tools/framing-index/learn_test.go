package main

import (
	"fmt"
	"math"
	"slices"
	"testing"
	"time"
)

func feedbackFixture() []feedbackSample {
	var samples []feedbackSample
	for day := range 12 {
		start := time.Date(2026, 1, day+1, 4, 0, 0, 0, time.UTC).Unix()
		samples = append(samples, feedbackSample{start, .85, true}, feedbackSample{start + 1, .63, true},
			feedbackSample{start + 2, .41, false}, feedbackSample{start + 3, .58, false})
	}
	return samples
}

func TestFeedbackSplitByDate(t *testing.T) {
	samples := feedbackFixture()
	// 第八天本地 23:59:59 与第九天 00:00:01 不能分别进入训练和验证。
	boundary := time.Date(2026, 1, 8, 16, 0, 0, 0, time.UTC).Unix()
	samples = append(samples, feedbackSample{boundary - 1, .63, true}, feedbackSample{boundary + 1, .63, true})
	slices.Reverse(samples)
	train, holdout := splitFeedback(samples)
	if len(train) != 32 || len(holdout) != 17 || holdout[0].stamp != boundary+1 || train[len(train)-1].stamp >= boundary-599 {
		t.Fatalf("split train=%d holdout=%d", len(train), len(holdout))
	}
	if feedbackCounts(train).days != 8 || feedbackCounts(holdout).days != 4 || train[len(train)-1].day() == holdout[0].day() {
		t.Fatal("date leakage")
	}
}

func TestFeedbackCalibration(t *testing.T) {
	samples := feedbackFixture()
	before := measureFeedback(samples, baseCut)
	if before.precision != 1 || before.recall != .5 || before.f1 != 2.0/3 {
		t.Fatalf("baseline %+v", before)
	}
	if got := fitFeedback("snow", samples); got != .625 {
		t.Fatalf("lower threshold %v", got)
	}
	// 训练区可以改善召回，但验证区引入误报。即使 F1 提升也必须拒绝。
	samples[34].score = .63
	holdout := samples[32:]
	after := measureFeedback(holdout, .625)
	if after.f1 <= before.f1 || after.precision >= before.precision {
		t.Fatal("invalid test fixture")
	}
	if got := fitFeedback("snow", samples); got != baseCut {
		t.Fatalf("precision regression %v", got)
	}
	// 验证集若单独选 .60 可以改善，训练只选出了 .625，不能根据验证结果二次择优。
	for i := 32; i < len(samples); i += 4 {
		samples[i+1].score = .61
		samples[i+2].score = .4
	}
	if got := fitFeedback("snow", samples); got != baseCut {
		t.Fatalf("tuned on holdout %v", got)
	}
	for i := 0; i < len(samples); i += 4 {
		samples[i+1].score = .8
		samples[i+2].score = .66
	}
	if got := fitFeedback("portrait", samples); got != .675 {
		t.Fatalf("higher threshold %v", got)
	}
}

func TestFeedbackInsufficient(t *testing.T) {
	for _, mode := range []string{"empty", "few", "burst", "positive_only", "one_day_gain", "one_day_negative"} {
		t.Run(mode, func(t *testing.T) {
			samples := feedbackFixture()
			switch mode {
			case "empty":
				samples = nil
			case "few":
				samples = samples[:47]
			case "burst":
				for i := range samples {
					samples[i].stamp = samples[0].stamp + int64(i)
				}
			case "positive_only":
				for i := range samples {
					samples[i].yes = true
				}
			case "one_day_gain":
				for i := 33; i < 45; i += 4 {
					samples[i].score = .9
				}
			case "one_day_negative":
				for i := range samples {
					if !samples[i].yes {
						samples[i].stamp = samples[0].stamp
					}
				}
			}
			if got := fitFeedback("snow", samples); got != baseCut {
				t.Fatalf("unsafe adjustment %v", got)
			}
		})
	}
}

func TestFeedbackLabelsAndScores(t *testing.T) {
	rows := map[string]*asset{"target": {Snow: .63, Portrait: .63, Scores: [4]float64{1, 2, 3, 4}}}
	labels := map[string][2]string{"missing": {"yes", "yes"}}
	for i, s := range feedbackFixture() {
		id := fmt.Sprint(i)
		rows[id] = &asset{Stamp: s.stamp, Snow: s.score, Portrait: s.score}
		labels[id] = [2]string{[]string{"yes", "example", "no", "no"}[i%4], []string{"", "unsure", "no", "no"}[i%4]}
	}
	calibrateFeedback(rows, labels)
	a := rows["target"]
	if a.Snow < .65 || a.Portrait != .63 || a.Scores != [4]float64{1, 2, 3, 4} {
		t.Fatalf("topic isolation %+v", a)
	}
	for _, cut := range []float64{.6, .625, .65, .675, .7} {
		prev := 0.0
		for i := 0; i <= 1000; i++ {
			x := float64(i) / 1000
			got := calibratedScore(x, cut)
			if got < prev || got > 1 || (x <= .35 && got != x) || (got >= .65) != (x >= cut) || (cut == baseCut && got != x) {
				t.Fatalf("cut=%.3f raw=%.3f calibrated=%v", cut, x, got)
			}
			prev = got
		}
		if calibratedScore(math.Nextafter(cut, 0), cut) >= .65 {
			t.Fatal("rounding crossed threshold")
		}
	}
}
