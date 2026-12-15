package domain

import (
	_ "embed"
	"fmt"
	"strconv"
	"strings"
)

//go:embed semantic-v1.psv
var vocabulary string

const SemanticModel = "nllb-clip-base-siglip__v1"

type Concept struct {
	ID, ZH, EN, Aliases, Category, Role, Source, Prompt, Negative string
	Formal, Candidate                                             float64
	Version                                                       int
}

var Concepts []Concept
var conceptNames = map[string]int{}

func init() {
	for _, line := range strings.Split(strings.TrimSpace(vocabulary), "\n")[1:] {
		p := strings.Split(line, "|")
		a, e := strconv.ParseFloat(p[9], 64)
		b, f := strconv.ParseFloat(p[10], 64)
		v, g := strconv.Atoi(p[11])
		if e != nil || f != nil || g != nil || !(b < a && a <= 1 && b > 0) || v < 1 {
			panic(fmt.Sprintf("invalid concept %s", p[0]))
		}
		c := Concept{p[0], p[1], p[2], p[3], p[4], p[5], p[6], p[7], p[8], a, b, v}
		for _, name := range strings.Split(c.ZH+","+c.EN+","+c.Aliases, ",") {
			if name != "" {
				conceptNames[strings.ToLower(name)] = len(Concepts)
			}
		}
		Concepts = append(Concepts, c)
	}
}
func LookupConcept(name string) (Concept, bool) {
	i, ok := conceptNames[strings.ToLower(strings.TrimSpace(name))]
	if !ok {
		return Concept{}, false
	}
	return Concepts[i], true
}

// 空格分隔 AND，英文多词名称按最长词优先。未知片段只做字面检索。
type SemanticTerm struct {
	Text    string
	Concept Concept
}

func SemanticTerms(q string) []SemanticTerm {
	words := strings.Fields(q)
	var out []SemanticTerm
	for len(words) > 0 {
		n := min(len(words), 8)
		for ; n > 1; n-- {
			if _, ok := LookupConcept(strings.Join(words[:n], " ")); ok {
				break
			}
		}
		name := strings.Join(words[:n], " ")
		c, _ := LookupConcept(name)
		out = append(out, SemanticTerm{name, c})
		words = words[n:]
		if len(out) > 8 {
			return []SemanticTerm{{Text: strings.TrimSpace(q)}}
		}
	}
	return out
}

type SemanticProgress struct {
	Total     int  `json:"total"`
	Completed int  `json:"completed"`
	Failures  int  `json:"failures"`
	Retries   int  `json:"retries"`
	Paused    bool `json:"paused"`
}

// 词条 ID 与旧摄影专题分开，避免雪山、美食等同名主题改变旧链接的含义。
func SemanticTopic(theme string) (Concept, bool) {
	id, ok := strings.CutPrefix(theme, "semantic:")
	if ok {
		for _, c := range Concepts {
			if c.ID == id && c.Formal < 1 {
				return c, true
			}
		}
	}
	return Concept{}, false
}
