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
	if len(g.edges) != 4 || g.edges[2].Kind != "time" || g.edges[3].Kind != "time" {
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

func TestPeopleGraphTime(t *testing.T) {
	g := newGraphBuilder()
	g.add(graphPhoto{"a1", 1, []string{"a"}, nil})
	g.add(graphPhoto{"a2", 20, []string{"a"}, []string{"x"}})
	g.add(graphPhoto{"b", 320, []string{"b"}, []string{"y"}})
	g.add(graphPhoto{"c", 621, []string{"c"}, nil})
	g.add(graphPhoto{"d", 621, []string{"d"}, nil})
	if len(g.edges) != 1 || g.edges[0].Kind != "time" || g.edges[0].Other != "a2" || g.edges[0].GapSeconds != 300 || g.edges[0].To != "b" {
		t.Fatal(g.edges)
	}
	g = newGraphBuilder()
	g.add(graphPhoto{"a", 1, []string{"a"}, []string{"x"}})
	g.add(graphPhoto{"b", 2, []string{"b"}, []string{"x"}})
	if len(g.edges) != 1 || g.edges[0].Kind != "near" || g.edges[0].GapSeconds != 1 {
		t.Fatal(g.edges)
	}
	g = newGraphBuilder()
	for _, who := range []string{"a", "b", "c", "d", "e", "f", "g", "h", "i"} {
		g.add(graphPhoto{who, 1, []string{who}, nil})
	}
	g.add(graphPhoto{"j", 2, []string{"j"}, nil})
	if len(g.edges) != 0 {
		t.Fatal(g.edges)
	}
}

func TestPeopleGraphTimeMigration(t *testing.T) {
	s := graphSnapshot{Photos: map[string]graphPhoto{"a": {"a", 86390, []string{"a"}, nil}, "b": {"b", 86410, []string{"b"}, nil}}, Days: map[int64]graphDay{}}
	s.update(nil)
	if v := s.edges(); len(v) != 1 || v[0].Kind != "time" || v[0].GapSeconds != 20 {
		t.Fatal(v)
	}
	if s.update(nil) != 0 {
		t.Fatal("replayed")
	}
	s.update(map[string]graphPhoto{"a": {}})
	if len(s.edges()) != 0 {
		t.Fatal("stale time link")
	}
}

func TestPeopleGraphSampleDays(t *testing.T) {
	var s graphSnapshot
	m := map[string]graphPhoto{}
	for i, id := range []string{"a", "b", "c"} {
		m[id] = graphPhoto{id, int64(i * 50000), []string{"x", "y"}, nil}
	}
	s.update(m)
	for range 2 {
		edge := s.edges()[0]
		if len(edge.Samples) != 3 || edge.Days != 2 || edge.Samples[0].Photo != "a" || edge.Samples[2].Photo != "c" {
			t.Fatal(edge)
		}
	}
	s.update(map[string]graphPhoto{"c": {}})
	if edge := s.edges()[0]; edge.Days != 1 || len(edge.Samples) != 2 {
		t.Fatal(edge)
	}
}
