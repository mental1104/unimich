package postgres

import "testing"

func TestPeopleGraph(t *testing.T) {
	g := newGraphBuilder()
	albums := []string{"x", "y"}
	g.add(graphPhoto{"1", 1, []string{"a", "b"}, albums})
	g.add(graphPhoto{"2", 2, []string{"b"}, albums})
	g.add(graphPhoto{"3", 902, []string{"a", "b"}, nil})
	g.add(graphPhoto{"4", 3000, []string{"a", "b"}, albums})
	if len(g.edges) != 2 || g.edges[0].Count != 3 || g.edges[0].Events != 2 || g.edges[1].From != "a" || g.edges[1].To != "b" || g.edges[1].Count != 1 || g.edges[1].Other != "1" {
		t.Fatal(g.edges)
	}
	for range 5 {
		g.add(graphPhoto{albums: albums, at: 3001})
	}
	g.add(graphPhoto{"5", 3002, []string{"c"}, albums})
	if len(g.edges) != 2 {
		t.Fatal(g.edges)
	}
}
