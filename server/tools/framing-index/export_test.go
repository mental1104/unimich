package main

import (
	"context"
	"database/sql"
	"math"
	"os"
	"strings"
	"testing"
	"time"
)

const (
	testOwner       = "01234567-0123-0123-0123-0123456789ab"
	testID          = "11234567-0123-0123-0123-0123456789ab"
	testVersion     = "012345678901234567890123456789ab"
	exampleAnalysis = `{"width":800,"height":600,"points":[{"x":0.3,"y":0.2,"confidence":0.91,"kind":"peak"},{"x":0.7,"y":0.6,"confidence":0.97,"kind":"eye"}]}`
)

func TestSnapshot(t *testing.T) {
	t.Chdir(t.TempDir())
	ctx := context.Background()
	st := state{Owner: testOwner, Rows: map[string]*asset{testID: {ID: testID, Version: testVersion, Analysis: exampleAnalysis, Snow: .82, Portrait: .92}}}
	if err := snapshot(ctx, st, true, false); err != nil {
		t.Fatal(err)
	}
	// 发布失败必须保留上一个完整快照。
	st.Rows[testID].Analysis = "{}"
	if snapshot(ctx, st, true, false) == nil {
		t.Fatal("invalid analysis accepted")
	}
	db, e := sql.Open("sqlite3", "file:snapshot.sqlite?mode=ro")
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	var raw string
	var snow, portrait float64
	e = db.QueryRow("select analysis,snow,portrait from photos indexed by snow_order where owner=? and id=? and version=?", testOwner, testID, testVersion).Scan(&raw, &snow, &portrait)
	if e != nil || raw != exampleAnalysis || snow < .65 || portrait <= snow || portrait > .92 {
		t.Fatalf("invalid published record %v", e)
	}
	if _, err := os.Stat("published"); !os.IsNotExist(err) {
		t.Fatal("published marker without publish")
	}
}

func TestOrderingAndEvidence(t *testing.T) {
	for _, score := range []float64{0, .349, .35, .649, .65, .651, .93, 1} {
		for _, strength := range []float64{0, .5, 1} {
			got := ordered(score, strength)
			if (got >= .65) != (score >= .65) || (got >= .35) != (score >= .35) || got > 1 {
				t.Fatal("changed bucket")
			}
		}
	}
	a := asset{ID: testID, Version: testVersion, Snow: .001, Portrait: .84, Analysis: exampleAnalysis}
	_, _, raw, e := project(&a)
	if e != nil || strings.Contains(raw, "peak") || !strings.Contains(raw, "eye") || a.Analysis != exampleAnalysis {
		t.Fatal("wrong topic or mutated source")
	}
	a.Snow = math.NaN()
	if _, _, _, e = project(&a); e == nil {
		t.Fatal("NaN score accepted")
	}
}

func TestReentry(t *testing.T) {
	known := asset{ID: "complete", Portrait: .7, Analysis: exampleAnalysis}
	high := asset{ID: "candidate", Snow: .95}
	human := asset{ID: "manual", Priority: true}
	rows := map[string]*asset{"complete": &known, "candidate": &high, "manual": &human, "no": {Snow: .349}, "later": {Snow: .5, Next: time.Now().Add(time.Hour).Unix()}, "failed": {Attempts: 3, Snow: 1}}
	q := candidates(rows)
	if len(q) != 2 || q[0] != &human || q[1] != &high {
		t.Fatal("bad reentry or priority")
	}
}

func TestRejectInvalidInput(t *testing.T) {
	for _, raw := range []string{"{}", strings.Replace(exampleAnalysis, "peak", "unknown", 1), strings.Replace(exampleAnalysis, "0.3", "-0.3", 1)} {
		if _, ok := readResult([]byte(raw)); ok {
			t.Fatal("bad detection accepted")
		}
	}
	for _, path := range []string{"../foo", "/data/thumbs/name.jpeg", testOwner + "/ab/12/" + testID + "_preview.jpeg\nfoo"} {
		if safeThumb.MatchString(path) {
			t.Fatal("bad path accepted")
		}
	}
	if _, err := unpack("AAAA"); err == nil {
		t.Fatal("bad embedding accepted")
	}
	if err := unit(&vector{}); err == nil {
		t.Fatal("zero embedding accepted")
	}
}

func TestManualAndRidgeUpgrade(t *testing.T) {
	a := asset{ID: testID, Version: testVersion, Analysis: exampleAnalysis, Snow: .7, manual: &[2]float64{.4, .2}}
	errors := correctionErrors(&a)
	if math.Abs(errors["peak"]-.08) > 1e-6 || errors["eye"] < .2 {
		t.Fatal("wrong diagonal")
	}
	rows := map[string]*asset{testID: &a}
	if len(candidates(rows)) != 0 {
		t.Fatal("existing summit repeated")
	}
	a.Analysis = strings.Replace(exampleAnalysis, "peak", "eye", 1)
	if len(candidates(rows)) != 1 {
		t.Fatal("did not revisit missed summit")
	}
	a.RidgeRevision = ridgeRevision
	if len(candidates(rows)) != 0 {
		t.Fatal("infinite revision retry")
	}
}
func TestOnlyAddSummit(t *testing.T) {
	old := strings.Replace(exampleAnalysis, "peak", "person", 1)
	extra := visionResult{800, 600, []detection{{Kind: "peak", X: .1, Y: .2, Confidence: .7}}}
	raw, ok := mergeRidge(old, extra)
	parsed, valid := readResult([]byte(raw))
	if !ok || !valid || len(parsed.Points) != 3 || parsed.Points[1].Kind != "eye" || parsed.Points[2].X != .1 {
		t.Fatal("original candidates changed")
	}
	extra.Height++
	if _, ok = mergeRidge(old, extra); ok {
		t.Fatal("mixed previews")
	}
}

func TestExposureRequiredBeforeQueue(t *testing.T) {
	prev := progressState
	defer func() { progressState = prev }()
	rows := map[string]*asset{}
	f := []string{testID, testVersion, "100", testOwner + "/ab/12/" + testID + "_preview.jpeg", "0.5", "revision", "t", "t", "", "", "face"}
	for _, pair := range [][2]string{{"", ""}, {"2.8", ""}, {"", "1/60"}, {"4", "1/0"}} {
		f[8], f[9] = pair[0], pair[1]
		if err := addCapture(rows, testOwner, f); err != nil || len(rows) != 0 {
			t.Fatal("ineligible seed entered photography catalog", err)
		}
	}
	if len(photoQueue(rows, 0)) != 0 || progressState.Completed != 0 {
		t.Fatal("filtered photos counted")
	}
	f[8], f[9] = "4", "1/200"
	if err := addCapture(rows, testOwner, f); err != nil {
		t.Fatal(err)
	}
	if q := photoQueue(rows, 0); len(q) != 1 || q[0].ID != testID || q[0].faces != "face" {
		t.Fatal("eligible photo or face data lost")
	}
}

func TestFilteredSnapshotCanBecomeEmpty(t *testing.T) {
	t.Chdir(t.TempDir())
	prev := photoMode
	photoMode = true
	defer func() { photoMode = prev }()
	st := state{Owner: testOwner, Rows: map[string]*asset{testID: {ID: testID, Version: testVersion}}}
	if err := snapshot(t.Context(), st, true, false); err != nil {
		t.Fatal(err)
	}
	delete(st.Rows, testID)
	if err := snapshot(t.Context(), st, true, false); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite3", "file:snapshot.sqlite?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var owner string
	var photos, reviews int
	err = db.QueryRow("select owner,(select count(*) from photos),(select count(*) from reviews) from catalog").Scan(&owner, &photos, &reviews)
	if err != nil || owner != testOwner || photos != 0 || reviews != 0 {
		t.Fatal("empty snapshot retained results or lost owner", err)
	}
}
