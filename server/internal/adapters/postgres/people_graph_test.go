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
		g.add(graphPhoto{Albums: albums, At: 3001})
	}
	g.add(graphPhoto{"5", 3002, []string{"c"}, albums})
	if len(g.edges) != 2 {
		t.Fatal(g.edges)
	}
}

func TestPeopleGraphDayBoundary(t *testing.T) {
	var s graphSnapshot
	first := graphPhoto{"1", 86395, []string{"a", "b"}, []string{"x"}}
	second := graphPhoto{"2", 86401, []string{"a", "b"}, []string{"x"}}
	s.update(map[string]graphPhoto{"1": first, "2": second})
	if e := s.edges(); len(e) != 3 || e[0].Events != 1 || e[0].Count != 2 {
		t.Fatal(e)
	}
	if n := s.update(map[string]graphPhoto{"1": first}); n != 0 {
		t.Fatal(n)
	}
	first.At = 86400 * 3
	s.update(map[string]graphPhoto{"1": first})
	if e := s.edges(); len(e) != 1 || e[0].Events != 2 {
		t.Fatal(e)
	}
	s.update(map[string]graphPhoto{"1": {}})
	if e := s.edges(); len(e) != 1 || e[0].Count != 1 || e[0].Photo != "2" {
		t.Fatal(e)
	}
}
