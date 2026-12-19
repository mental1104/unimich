package postgres

import (
	"testing"

	"github.com/mental1104/immich/server/internal/domain"
)

func TestSmartAlbumFormatFilter(t *testing.T) {
	for _, tc := range []struct {
		op         domain.SearchOperator
		value      string
		restricted bool
	}{
		{"endsWith", ".DNG", true}, {"endsWith", "jpg", true}, {"notLike", ".JpG", true}, {"like", ".heic", true},
		{"startsWith", "IMG_0042.JPG", false}, {"like", "IMG_0042.JPG", false}, {"endsWith", "2025", false},
	} {
		if formatFilter("originalFileName", tc.op, tc.value) != tc.restricted {
			t.Errorf("%s %q", tc.op, tc.value)
		}
	}
	if formatFilter("description", "like", ".jpg") {
		t.Fatal("description is not a format filter")
	}
}

func TestSmartAlbumNestedFormats(t *testing.T) {
	file := func(op domain.SearchOperator, value string) domain.SearchBranch {
		return domain.SearchBranch{Conditions: []domain.SearchCondition{{Field: "originalFileName", Operator: op, Value: domain.SearchValue{Kind: domain.SearchText, Text: value}}}}
	}
	any := func(groups ...domain.SearchBranch) domain.SearchBranch {
		return domain.SearchBranch{Conditions: []domain.SearchCondition{{Field: "forkGroups", Operator: "any", Value: domain.SearchValue{Kind: domain.SearchGroups, Groups: groups}}}}
	}
	dng, jpg := file("endsWith", ".dng"), file("endsWith", ".jpg")
	in := any(any(dng, jpg), any(jpg, file("startsWith", "IMG_")))
	got, ok, changed := expandableBranch(in)
	if !ok || !changed {
		t.Fatal("lost unrestricted path")
	}
	groups := got.Conditions[0].Value.Groups
	if len(groups) != 1 || len(groups[0].Conditions[0].Value.Groups) != 1 || groups[0].Conditions[0].Value.Groups[0].Conditions[0].Value.Text != "IMG_" {
		t.Fatal("unexpected version seeds", got)
	}
	if len(in.Conditions[0].Value.Groups) != 2 {
		t.Fatal("modified direct matches")
	}
}
