package main

import (
	"bytes"
	"encoding/gob"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const (
	personJSON = `{"kind":"person","x":0.5,"y":0.5,"confidence":0.8,"box":{"x":0.3,"y":0.1,"width":0.4,"height":0.8}}`
	faceJSON   = `{"kind":"face","x":0.5,"y":0.2,"confidence":0.9,"box":{"x":0.45,"y":0.15,"width":0.1,"height":0.1}}`
	singleJSON = `{"width":1000,"height":500,"points":[` + personJSON + `,` + faceJSON + `]}`
	maskJSON   = `{"kind":"silhouette","x":0.5,"y":0.48,"confidence":0.82,"box":{"x":0.29,"y":0.09,"width":0.41,"height":0.82}}`
	jointsJSON = `{"kind":"shoulders","x":0.47,"y":0.3,"confidence":0.75},{"kind":"hips","x":0.46,"y":0.48,"confidence":0.6},{"kind":"knees","x":0.48,"y":0.68,"confidence":0.9},{"kind":"ankles","x":0.49,"y":0.89,"confidence":0.93}`
)

func bodyLine(points string) []byte {
	return []byte(`{"width":1000,"height":500,"points":[` + points + `]}`)
}

func TestBodyCandidates(t *testing.T) {
	rows := map[string]*asset{
		"first":     {ID: "first", Analysis: string(bodyLine(faceJSON)), portraitConfirmed: true, Portrait: .11},
		"second":    {ID: "second", Analysis: singleJSON, Portrait: .65},
		"rejected":  {Analysis: singleJSON, Portrait: 1, portraitRejected: true},
		"snow":      {Analysis: singleJSON, Priority: true, snowConfirmed: true, Portrait: .64},
		"complete":  {Analysis: singleJSON, Portrait: 1, BodyRevision: bodyRevision},
		"later":     {Analysis: singleJSON, Portrait: 1, BodyNext: time.Now().Add(time.Hour).Unix()},
		"failed":    {Analysis: singleJSON, Portrait: 1, BodyAttempts: 3},
		"two":       {Analysis: string(bodyLine(personJSON + "," + personJSON)), Portrait: 1},
		"faces":     {Analysis: string(bodyLine(personJSON + "," + faceJSON + "," + faceJSON)), Portrait: 1},
		"different": {Analysis: strings.Replace(singleJSON, faceJSON, strings.ReplaceAll(faceJSON, "0.5", "0.9"), 1), Portrait: 1},
		"empty":     {Portrait: 1},
	}
	q := bodyCandidates(rows)
	if len(q) != 2 || q[0] != rows["first"] || q[1] != rows["second"] {
		t.Fatalf("queue %d", len(q))
	}
}

func TestBodyPreservesOriginal(t *testing.T) {
	a := asset{ID: testID, Version: testVersion, Portrait: .92, Snow: .9, Analysis: singleJSON, Attempts: 2, Next: 31, BodyAttempts: 1, BodyNext: 45}
	accepted, ok := applyVision(&a, bodyLine(maskJSON+","+jointsJSON), true, false)
	if !ok || len(accepted) != 5 || a.Attempts != 2 || a.Next != 31 || a.BodyAttempts != 0 || a.BodyNext != 0 || a.BodyRevision != 1 || a.RidgeRevision != 0 || !strings.Contains(a.Analysis, personJSON+","+faceJSON) {
		t.Fatalf("bad merge %+v", a)
	}
	_, _, raw, e := project(&a)
	if e != nil || !strings.Contains(raw, maskJSON) || !strings.Contains(raw, "ankles") {
		t.Fatalf("projection %v %s", e, raw)
	}
	// 同次运行混合补算山峰与初次分析，不得覆盖身体点。
	if _, ok = applyVision(&a, bodyLine(faceJSON+`,{"kind":"peak","x":0.4,"y":0.3,"confidence":0.6}`), false, false); !ok || !strings.Contains(a.Analysis, "ankles") || !strings.Contains(a.Analysis, "peak") {
		t.Fatal("ridge overwrote body")
	}
	var buf bytes.Buffer
	if err := gob.NewEncoder(&buf).Encode(a); err != nil {
		t.Fatal(err)
	}
	var restored asset
	if err := gob.NewDecoder(&buf).Decode(&restored); err != nil || len(bodyCandidates(map[string]*asset{"a": &restored})) != 0 || a.Analysis != restored.Analysis {
		t.Fatal("checkpoint requeued")
	}
}

func TestBodyAssociation(t *testing.T) {
	face := string(bodyLine(faceJSON))
	for _, tt := range []struct {
		name, source, points string
		count                int
		valid                bool
	}{
		{"empty", singleJSON, "", 0, true},
		{"mask", face, maskJSON, 1, true},
		{"face-only-no-anchor", face, jointsJSON, 0, true},
		{"pose", singleJSON, jointsJSON, 4, true},
		{"swapped-legs", singleJSON, maskJSON + "," + strings.Replace(jointsJSON, "0.89", "0.61", 1), 1, true},
		{"off-body", singleJSON, strings.Replace(jointsJSON, "0.49", "0.99", 1), 0, true},
		{"wrong-face", face, strings.Replace(maskJSON, "0.09", "0.25", 1), 0, false},
		{"face-above-silhouette", face, strings.Replace(strings.Replace(maskJSON, "0.09", "0.25", 1), "0.82}", "0.69}", 1), 0, true},
		{"wrong-person", string(bodyLine(personJSON)), strings.Replace(strings.Replace(maskJSON, "0.29", "0.05", 1), "0.5,", "0.26,", 1), 0, true},
		{"duplicate", singleJSON, maskJSON + "," + maskJSON, 0, false},
		{"unsupported", singleJSON, faceJSON, 0, false},
		{"out-of-image", singleJSON, strings.Replace(maskJSON, "0.29", "-0.01", 1), 0, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			a := asset{Analysis: tt.source}
			accepted, ok := applyVision(&a, bodyLine(tt.points), true, true)
			if ok != tt.valid || len(accepted) != tt.count || tt.count == 0 && a.Analysis != tt.source || ok != (a.BodyRevision == bodyRevision) {
				t.Fatalf("accepted %d valid %t", len(accepted), ok)
			}
		})
	}
}

func TestBodyRetryAndProtocol(t *testing.T) {
	a := asset{Analysis: singleJSON, Portrait: 1}
	line := []byte(`{"width":500,"height":1000,"points":[]}`)
	for range 3 {
		if _, ok := applyVision(&a, line, true, true); ok {
			t.Fatal("accepted rotated preview")
		}
		bodyFailure(&a)
		if a.BodyNext <= time.Now().Unix() || a.BodyRevision != 0 || a.Analysis != singleJSON || a.Attempts != 0 {
			t.Fatal("retry isolation")
		}
	}
	a.BodyNext = 0
	if len(bodyCandidates(map[string]*asset{"a": &a})) != 0 {
		t.Fatal("unbounded retry")
	}
	bin := filepath.Join(t.TempDir(), "vision")
	for _, version := range []string{"", "2", "1"} {
		if err := os.WriteFile(bin, []byte("#!/bin/sh\ntest \"$1\" = --body-version || exit 1\necho "+version+"\n"), 0700); err != nil {
			t.Fatal(err)
		}
		if err := checkBodyCLI(t.Context(), bin); (err == nil) != (version == "1") {
			t.Fatal("protocol", version)
		}
	}
}
