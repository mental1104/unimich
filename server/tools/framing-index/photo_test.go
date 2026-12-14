package main

import (
	"bufio"
	"bytes"
	"strings"
	"testing"
)

func TestPhotoTasks(t *testing.T) {
	old := &asset{ID: "old", Snow: .4, Priority: true, Analysis: exampleAnalysis}
	fresh := &asset{ID: "new", Portrait: .5}
	rows := map[string]*asset{"old": old, "new": fresh}
	q := photoQueue(rows, 12)
	if len(q) != 2 || q[0] != fresh || photoFlags(old) != 1 || photoFlags(fresh) != 2 {
		t.Fatal("new frames should precede replacement work")
	}
	old.Next = 13
	fresh.Attempts = 3
	if len(photoQueue(rows, 12)) != 0 || len(photoQueue(rows, 13)) != 1 {
		t.Fatal("retry budget")
	}
	if _, ok := applyPhoto(old, []byte(`{"width":800,"height":600,"points":[]}`)); !ok || strings.Contains(old.Analysis, "eye") || old.Attempts != 0 {
		t.Fatal("replace entire legacy result")
	}
	if len(photoQueue(rows, 30)) != 1 {
		t.Fatal("incomplete review not requeued")
	}
	old.Review = &reviewRecord{}
	if len(photoQueue(rows, 30)) != 0 {
		t.Fatal("success requeued")
	}
	fresh.faces = "800,600,10,10,200,200"
	if len(photoQueue(rows, 30)) != 1 || fresh.Attempts != 0 {
		t.Fatal("face dependency")
	}
	old.portraitConfirmed = true
	if photoFlags(old) != 3 || len(photoQueue(rows, 30)) != 2 {
		t.Fatal("both branches")
	}
}

func TestPhotoAssociation(t *testing.T) {
	const pair = `{"kind":"eye","x":0.3,"y":0.3,"confidence":0.8},{"kind":"eye","x":0.5,"y":0.3,"confidence":0.8}`
	const box = "1000,500,200,100,650,220"
	for _, test := range []struct {
		boxes string
		want  int
	}{{box, 2}, {box + ";" + box, 0}, {"", 0}, {"500,1000,20,20,450,900", 0}} {
		a := &asset{Portrait: .6, faces: test.boxes}
		pts, ok := applyPhoto(a, bodyLine(pair))
		if !ok {
			t.Fatal("failed to analyze frame")
		}
		n := 0
		for _, p := range pts {
			if p.Kind == "eye" {
				n++
			}
		}
		if n != test.want {
			t.Fatalf("got %d eyes, want %d", n, test.want)
		}
	}
	a := &asset{Analysis: exampleAnalysis, Snow: 1}
	for _, input := range [][]byte{bodyLine(pair), []byte("broken"), bodyLine(`{"kind":"peak","x":1.1}`)} {
		if _, ok := applyPhoto(a, input); ok || a.Analysis != exampleAnalysis || a.PhotoKey != "" {
			t.Fatal("wrong branch or invalid result replaced known analysis")
		}
	}
}

func TestPhotoHandshake(t *testing.T) {
	var dst bytes.Buffer
	if err := handshake(&dst, bufio.NewReader(strings.NewReader(recipeHex+"\n"))); err != nil || !bytes.Equal(dst.Bytes(), recipe[:]) {
		t.Fatal("invalid handshake")
	}
	if err := handshake(&dst, bufio.NewReader(strings.NewReader("apple-vision\n"))); err == nil {
		t.Fatal("unversioned helper accepted")
	}
}

func TestPhotoRecovery(t *testing.T) {
	pending := &asset{ID: "retry", Snow: .4, Analysis: exampleAnalysis, Attempts: 3, PhotoAttemptKey: "previous"}
	other := &asset{ID: "old", Snow: .4, Analysis: exampleAnalysis, Stamp: 200}
	q := photoQueue(map[string]*asset{"retry": pending, "old": other}, 10)
	if len(q) != 2 || q[0] != pending || pending.Attempts != 0 {
		t.Fatal("new recipe should recover exhausted work")
	}
	if _, ok := applyPhoto(pending, []byte(`{"width":800,"height":12000,"points":[]}`)); !ok {
		t.Fatal("reduced preview must retain original geometry")
	}
	if _, ok := applyPhoto(pending, []byte(`{"width":320,"height":40000,"points":[]}`)); !ok {
		t.Fatal("long preview geometry rejected")
	}
	if _, ok := applyPhoto(pending, []byte(`{"width":120,"height":65501,"points":[]}`)); ok {
		t.Fatal("impossible JPEG accepted")
	}
	if _, ok := applyPhoto(pending, []byte(`{"width":13000,"height":12000,"points":[]}`)); ok {
		t.Fatal("oversized preview accepted")
	}
}
