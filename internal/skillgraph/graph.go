// Package skillgraph loads the skill taxonomy from skills.json and answers
// questions about it: lookup by id or name, parents, children and siblings.
//
// The graph only knows "is a kind of" (parent) relations. Prerequisites,
// transfer between skills and effort estimates live in package catalog.
package skillgraph

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
)

// Skill is one node of the taxonomy.
type Skill struct {
	ID       int    `json:"id"`
	Name     string `json:"name"`
	ParentID *int   `json:"parent_id"`
}

// Graph is an immutable, indexed view of the skill taxonomy.
// It is safe for concurrent use once built.
type Graph struct {
	byID     map[int]Skill
	byName   map[string]int
	children map[int][]int
}

// Load reads a skills.json file from disk.
func Load(path string) (*Graph, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("open skill graph: %w", err)
	}
	defer f.Close()
	return Parse(f)
}

// Parse decodes a skills.json document. Parents that are missing from the
// document are tolerated: the skill is then treated as a root.
func Parse(r io.Reader) (*Graph, error) {
	var skills []Skill
	if err := json.NewDecoder(r).Decode(&skills); err != nil {
		return nil, fmt.Errorf("decode skill graph: %w", err)
	}
	g := &Graph{
		byID:     make(map[int]Skill, len(skills)),
		byName:   make(map[string]int, len(skills)),
		children: make(map[int][]int),
	}
	for _, s := range skills {
		if _, dup := g.byID[s.ID]; dup {
			return nil, fmt.Errorf("duplicate skill id %d", s.ID)
		}
		g.byID[s.ID] = s
		g.byName[normalize(s.Name)] = s.ID
	}
	for _, s := range skills {
		if p, ok := g.Parent(s.ID); ok {
			g.children[p.ID] = append(g.children[p.ID], s.ID)
		}
	}
	return g, nil
}

// Len reports the number of skills.
func (g *Graph) Len() int { return len(g.byID) }

// ByID returns the skill with the given id.
func (g *Graph) ByID(id int) (Skill, bool) {
	s, ok := g.byID[id]
	return s, ok
}

// ByName finds a skill by name, ignoring case and surrounding space.
func (g *Graph) ByName(name string) (Skill, bool) {
	id, ok := g.byName[normalize(name)]
	if !ok {
		return Skill{}, false
	}
	return g.byID[id], true
}

// Parent returns the parent of a skill if it has one present in the graph.
func (g *Graph) Parent(id int) (Skill, bool) {
	s, ok := g.byID[id]
	if !ok || s.ParentID == nil {
		return Skill{}, false
	}
	p, ok := g.byID[*s.ParentID]
	return p, ok
}

// Children returns the direct children of a skill, sorted by name.
func (g *Graph) Children(id int) []Skill {
	return g.sortedSkills(g.children[id])
}

// Siblings returns skills sharing the same parent, excluding the skill itself.
func (g *Graph) Siblings(id int) []Skill {
	p, ok := g.Parent(id)
	if !ok {
		return nil
	}
	var out []Skill
	for _, c := range g.Children(p.ID) {
		if c.ID != id {
			out = append(out, c)
		}
	}
	return out
}

// All returns every skill sorted by name.
func (g *Graph) All() []Skill {
	ids := make([]int, 0, len(g.byID))
	for id := range g.byID {
		ids = append(ids, id)
	}
	return g.sortedSkills(ids)
}

func (g *Graph) sortedSkills(ids []int) []Skill {
	out := make([]Skill, 0, len(ids))
	for _, id := range ids {
		out = append(out, g.byID[id])
	}
	slices.SortFunc(out, func(a, b Skill) int { return strings.Compare(a.Name, b.Name) })
	return out
}

func normalize(name string) string {
	return strings.ToLower(strings.TrimSpace(name))
}
