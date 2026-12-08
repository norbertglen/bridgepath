package skillgraph

import (
	"strings"
	"testing"
)

const sample = `[
  {"id": 7, "name": "JavaScript", "parent_id": null},
  {"id": 26, "name": "TypeScript", "parent_id": 7},
  {"id": 9, "name": "React.js", "parent_id": 7},
  {"id": 749, "name": "Power Platform", "parent_id": 743}
]`

func TestParse(t *testing.T) {
	g, err := Parse(strings.NewReader(sample))
	if err != nil {
		t.Fatal(err)
	}
	if g.Len() != 4 {
		t.Errorf("Len = %d, want 4", g.Len())
	}

	s, ok := g.ByName("  typescript ")
	if !ok || s.ID != 26 {
		t.Fatalf("ByName(typescript) = %v, %v", s, ok)
	}
	if p, ok := g.Parent(26); !ok || p.Name != "JavaScript" {
		t.Errorf("Parent(TypeScript) = %v, %v", p, ok)
	}
	if sib := g.Siblings(26); len(sib) != 1 || sib[0].Name != "React.js" {
		t.Errorf("Siblings(TypeScript) = %v", sib)
	}
	if _, ok := g.Parent(749); ok {
		t.Error("a parent missing from the file should be treated as no parent")
	}
}

func TestParseRejectsDuplicates(t *testing.T) {
	_, err := Parse(strings.NewReader(`[{"id":1,"name":"A"},{"id":1,"name":"B"}]`))
	if err == nil {
		t.Fatal("want error for duplicate ids")
	}
}

func TestLoadStarterKit(t *testing.T) {
	g, err := Load("../../skills.json")
	if err != nil {
		t.Fatal(err)
	}
	if g.Len() != 100 {
		t.Errorf("starter kit has %d skills, want 100", g.Len())
	}
}
