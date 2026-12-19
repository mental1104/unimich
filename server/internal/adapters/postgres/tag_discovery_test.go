package postgres

import (
	"strconv"
	"testing"
)

func TestVisualMining(t *testing.T) {
	var samples []visualSample
	for i := 0; i < 8; i++ {
		id := strconv.Itoa(i)
		samples = append(samples, visualSample{id, id, []float32{1, 0}, []string{"beach", "cat"}})
	}
	samples[6].day = "1"
	samples[7].vector = []float32{0, 1}
	got := mineVisual(samples)
	if len(got) != 1 || got[0].Days != 6 || got[0].Similarity != 100 {
		t.Fatal(got)
	}
	if !seenDiscovery(got[0], map[string]bool{discoveryKey("猫 沙滩"): true}, nil) {
		t.Fatal("name")
	}
	if !seenDiscovery(got[0], nil, []map[string]bool{{"0": true, "1": true, "2": true, "3": true, "4": true}}) {
		t.Fatal("overlap")
	}
	if seenDiscovery(got[0], nil, []map[string]bool{{"1": true}}) {
		t.Fatal("partial")
	}
	if len(mineVisual(samples[:5])) != 0 {
		t.Fatal("insufficient")
	}
	for i := range samples {
		samples[i].day = "same"
	}
	if len(mineVisual(samples)) != 0 {
		t.Fatal("burst")
	}
}
