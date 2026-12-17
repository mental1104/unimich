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
