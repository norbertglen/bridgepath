package catalog

import (
	"strings"
	"testing"

	"bridgepath/internal/skillgraph"
)

func TestDefaultMatchesSkillGraph(t *testing.T) {
	g, err := skillgraph.Load("../../skills.json")
	if err != nil {
		t.Fatal(err)
	}
	c, err := Default(g)
	if err != nil {
		t.Fatalf("embedded catalog does not match skills.json: %v", err)
	}
	if _, ok := c.Goal("go-backend"); !ok {
		t.Error("missing go-backend goal")
	}
	if m := c.Milestone("Golang", 3); !m.NewModel {
		t.Error("goroutines should be marked as a new mental model")
	}
	if m := c.Milestone("Redis", 1); !strings.Contains(m.Title, "Redis") {
		t.Errorf("generic milestone title = %q", m.Title)
	}
	if h := c.Meta("Unknown skill").Hours; h != DefaultHours {
		t.Errorf("default hours = %v", h)
	}
}

func TestValidateCatchesTypos(t *testing.T) {
	g, err := skillgraph.Parse(strings.NewReader(`[{"id":1,"name":"Golang"}]`))
	if err != nil {
		t.Fatal(err)
	}
	c := Catalog{
		Goals:     []Goal{{ID: "x", Requires: []Requirement{{Skill: "Golnag", Level: 3}, {Skill: "Golang", Level: 9}}}},
		Transfers: []Transfer{{From: "Golang", To: "Golang", Factor: 1.5}},
	}
	err = c.Validate(g)
	if err == nil {
		t.Fatal("want errors")
	}
	for _, want := range []string{`unknown skill "Golnag"`, "level 9", "factor 1.50"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not mention %q", err, want)
		}
	}
}
