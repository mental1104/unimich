package main

import (
	"bytes"
	"encoding/gob"
	"os"
	"strconv"
	"testing"
)

func TestReviewCheckpoint(t *testing.T) {
	t.Chdir(t.TempDir())
	st := state{Owner: testOwner, Revision: "saved", Rows: map[string]*asset{}}
	for i := range checkpointChunk + 1 {
		id := strconv.Itoa(i)
		st.Rows[id] = &asset{ID: id, Version: testVersion, Review: &reviewRecord{Role: "overall", Signature: []byte{byte(i)}}}
	}
	var legacy bytes.Buffer
	if err := gob.NewEncoder(&legacy).Encode(st); err != nil {
		t.Fatal(err)
	}
	if err := save(st); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile("state.gob")
	if err != nil {
		t.Fatal(err)
	}
	for _, data := range [][]byte{legacy.Bytes(), raw} {
		var restored state
		if err := readCheckpoint(bytes.NewReader(data), &restored); err != nil {
			t.Fatal(err)
		}
		if restored.Owner != testOwner || restored.Revision != "saved" || len(restored.Rows) != len(st.Rows) {
			t.Fatal("incomplete checkpoint")
		}
		for id, a := range st.Rows {
			b := restored.Rows[id]
			if b == nil || b.ID != id || b.Version != a.Version || b.Review.Role != "overall" || !bytes.Equal(b.Review.Signature, a.Review.Signature) {
				t.Fatal("lost review")
			}
		}
	}
	for _, bad := range [][]byte{raw[:len(raw)-10], append(bytes.Clone(raw), 0)} {
		if readCheckpoint(bytes.NewReader(bad), &state{}) == nil {
			t.Fatal("corrupt checkpoint accepted")
		}
	}
	st.Rows["bad"] = &asset{ID: "other"}
	if save(st) == nil {
		t.Fatal("invalid ID accepted")
	}
	data, err := os.ReadFile("state.gob")
	if err != nil || !bytes.Equal(raw, data) {
		t.Fatal("failed checkpoint replaced active file")
	}
}
