package main

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"time"
)

var prompts = []string{
	"a photograph of a snow covered mountain peak", "a range of distant snow capped mountains", "the golden light of sunrise on a snowy mountain summit", "a glacier on a steep rocky mountain", "snowy mountains reflected in a lake", "snow peaks towering above clouds", "a person in front of a snow covered mountain range",
	"a sky full of white clouds", "green hills and forested mountains without snow", "a flat snowy field in winter", "a city street with buildings", "a screenshot of a video game",
	"a portrait photograph of a person", "a candid portrait photo outdoors", "a full length travel portrait of a person", "a person posing with their back to the camera", "a group portrait of people smiling", "a closeup photograph of a face",
	"a landscape photograph with no people", "a photograph of a crowd in the distance", "a screenshot of an illustrated character", "an indoor room with furniture", "a page of text or a screenshot",
}

func dot(a, b *vector) float64 {
	var v float32
	for i, x := range a {
		v += x * b[i]
	}
	return float64(v)
}
func maxSim(v *vector, vs []vector) float64 {
	best := -1.0
	for i := range vs {
		best = max(best, dot(v, &vs[i]))
	}
	return best
}
func encode(v *vector, vs []vector) [4]float64 {
	return [4]float64{maxSim(v, vs[:7]), maxSim(v, vs[7:12]), maxSim(v, vs[12:18]), maxSim(v, vs[18:])}
}
func quantify(values []float64) []float64 {
	sort.Float64s(values)
	var q []float64
	if len(values) == 0 {
		return q
	}
	for _, fraction := range []float64{.05, .25, .5, .75, .9, .95, .99, .999} {
		q = append(q, values[int(fraction*float64(len(values)))])
	}
	return q
}
func summarize(rows map[string]*asset) {
	for i := 0; i < 2; i++ {
		for _, seed := range []bool{true, false} {
			var p, delta []float64
			high, low := 0, 0
			for _, a := range rows {
				if seed && !(i == 0 && a.SeedSnow || i == 1 && a.SeedPortrait) {
					continue
				}
				if a.Revision != "" && a.Scores == [4]float64{} {
					continue
				}
				p = append(p, a.Scores[i*2])
				delta = append(delta, a.Scores[i*2]-a.Scores[i*2+1])
				s := []float64{a.Snow, a.Portrait}[i]
				if s >= .65 {
					high++
				}
				if s >= .35 {
					low++
				}
			}
			fmt.Printf("topic=%d prior=%t n=%d featured=%d candidates=%d positive=%.4f margin=%.4f\n", i, seed, len(p), high, low, quantify(p), quantify(delta))
		}
	}
}
func logistic(x float64) float64 { return 1 / (1 + math.Exp(-x)) }
func rank(a *asset) {
	s := a.Scores
	a.Snow = logistic((s[0] - .105 + .8*(s[0]-s[1]-.045)) / .024)
	a.Portrait = logistic((s[2] + .02 + 1.2*(s[2]-s[3]-.055) + min(.085, math.Sqrt(a.Face)*.60)) / .026)
	if !a.Camera {
		a.Portrait *= .52
		a.Snow *= .55
	}
}
func syncCatalog(ctx context.Context, owner string, previous state) (state, error) {
	now := time.Now()
	rows, err := catalog(ctx, owner)
	if err != nil {
		return state{}, err
	}
	fmt.Printf("catalog=%d elapsed=%s\n", len(rows), time.Since(now))
	labels, err := feedback(ctx, owner, rows)
	if err != nil {
		return state{}, err
	}
	// 标注校准仅依赖已缓存的四项相似度。保留原空标签的摘要格式，避免重新传输全库向量。
	rev, _ := json.Marshal([]any{model, prompts, map[string][2]string{}})
	result := state{Owner: owner, Revision: digest(string(rev)), Rows: rows}
	var ids []string
	for _, a := range rows {
		b := previous.Rows[a.ID]
		if previous.Owner == owner && b != nil && b.Version == a.Version {
			a.Analysis = b.Analysis
			a.Review = b.Review
			a.PhotoKey, a.PhotoAttemptKey = b.PhotoKey, b.PhotoAttemptKey
			a.RidgeRevision = b.RidgeRevision
			a.BodyRevision, a.BodyAttempts, a.BodyNext = b.BodyRevision, b.BodyAttempts, b.BodyNext
			a.Next = b.Next
			a.Attempts = b.Attempts
			if b.Revision == a.Revision && previous.Revision == result.Revision {
				a.Scores = b.Scores
			}
		}
		if a.Scores == [4]float64{} {
			ids = append(ids, a.ID)
		}
	}
	if len(ids) > 0 {
		vs, e := promptVectors(ctx)
		if e != nil {
			return state{}, e
		}
		fmt.Printf("vectors required=%d elapsed=%s\n", len(ids), time.Since(now))
		if e := vectors(ctx, owner, rows, ids, func(a *asset, v vector) { a.Scores = encode(&v, vs) }); e != nil {
			return state{}, e
		}
	}
	for id, a := range rows {
		if a.Scores == [4]float64{} {
			if !photoMode {
				delete(rows, id)
			}
		} else {
			rank(a)
		}
	}
	calibrateFeedback(rows, labels)
	fmt.Printf("scored=%d elapsed=%s\n", len(rows), time.Since(now))
	return result, nil
}
