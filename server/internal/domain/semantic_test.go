package domain

import "testing"

func TestVocabularyV1(t *testing.T) {
	seen := map[string]bool{}
	for _, c := range Concepts {
		if seen[c.ID] || c.ID == "" || c.ZH == "" || c.EN == "" || c.Prompt == "" || c.Source == "" || c.Role == "" {
			t.Fatal(c.ID)
		}
		seen[c.ID] = true
	}
	terms := SemanticTerms("snow mountain 猫咪 notIndexed")
	if len(Concepts) < 300 || len(terms) != 3 || terms[0].Concept.ID != "snow_covered_mountains" || terms[1].Concept.ID != "cat" || terms[2].Concept.ID != "" {
		t.Fatal(terms)
	}
}
