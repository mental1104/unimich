package postgres

import (
	"github.com/mental1104/immich/server/internal/domain"
	"testing"
)

func TestExploreStorySelection(t *testing.T) {
	pick := func(id, day, stack string) storyPick {
		return storyPick{ExplorePhoto: domain.ExplorePhoto{ID: id, Day: day}, stack: stack, terms: []string{"cat"}}
	}
	a := pick("a", "2025-01-01", "a")
	b := pick("b", "2024-12-31", "b")
	c := pick("c", "2020-01-01", "c")
	d := pick("d", "2019-01-01", "c")
	e := pick("e", "2020-01-01", "e")
	f := pick("f", "2021-01-01", "f")
	g := pick("g", "2022-01-01", "g")
	groups := [][]storyPick{{a, b, c, d, e}}
	home := buildStories(groups, []storyPick{c, d, e, f}, nil, nil, false)
	if len(home) != 2 || home[0].Kind != "echo" || len(home[0].Photos) != 2 || home[0].Photos[1].ID != "c" || home[1].Kind != "outside" || len(home[1].Photos) != 2 {
		t.Fatal(home)
	}
	walk := buildStories(groups, nil, nil, nil, true)
	if len(walk) != 1 || walk[0].Kind != "walk" || len(walk[0].Photos) != 3 || walk[0].Photos[0].ID != "a" {
		t.Fatal(walk)
	}
	years := buildStories(nil, nil, nil, []storyPick{c, e, f, g}, false)
	if len(years) != 1 || years[0].Kind != "years" || len(years[0].Photos) != 3 {
		t.Fatal(years)
	}
	if len(buildStories(nil, nil, nil, nil, true)) != 0 {
		t.Fatal("empty anchor fallback")
	}
}

func TestExploreVisualDiversity(t *testing.T) {
	pick := func(id, day string, vector ...float32) storyPick {
		normalizeStoryVector(vector)
		return storyPick{ExplorePhoto: domain.ExplorePhoto{ID: id, Day: day}, stack: id, vector: vector, distance: 0.1}
	}
	a := pick("a", "2024-01-02", 1, 0, 0)
	b := pick("b", "2024-02-02", 9, 0.1, 0)
	c := pick("c", "2024-03-02", 0, 1, 0)
	d := pick("d", "2024-04-02", 0, 0, 1)
	e := pick("e", "2024-05-02", -1, 0, 0)
	walk := buildStories([][]storyPick{{a, b, c, d, e}}, nil, nil, nil, true)
	if len(walk) != 1 || len(walk[0].Photos) != 4 || walk[0].Photos[1].ID != "c" {
		t.Fatal(walk)
	}
	recurring := buildStories([][]storyPick{{a, b, c, d, e}}, nil, nil, nil, false)
	if len(recurring) != 1 || recurring[0].Kind != "recurring" {
		t.Fatal(recurring)
	}
	a.personal = true
	b.seen = true
	e.distance = 0.18
	results := buildStories([][]storyPick{{a, b, c, d, e}}, nil, nil, nil, false)
	if len(results) != 1 || results[0].Kind != "personal" || len(results[0].Photos) != 2 || results[0].Photos[0].ID != "c" {
		t.Fatal(results)
	}
}
