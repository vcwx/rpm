package dag

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/vcwx/rpm/models"
)

type Node struct {
	ID         string
	Target     *models.Target
	Deps       []*Node
	Dependents []*Node
}

type Graph struct {
	Nodes map[string]*Node
}

func NewGraph() *Graph {
	return &Graph{
		Nodes: make(map[string]*Node),
	}
}

func (g *Graph) SortedNodes() []*Node {
	return slices.SortedFunc(maps.Values(g.Nodes), func(left, right *Node) int {
		return cmp.Compare(left.ID, right.ID)
	})
}

func (g *Graph) AddTarget(t *models.Target) {
	id := t.ID()
	if _, exists := g.Nodes[id]; !exists {
		g.Nodes[id] = &Node{
			ID:         id,
			Target:     t,
			Deps:       make([]*Node, 0),
			Dependents: make([]*Node, 0),
		}
	}
}

func (g *Graph) Resolve(bundles map[string]*models.Bundle) error {
	for _, node := range g.SortedNodes() {
		for _, depRef := range node.Target.Deps {
			depID, err := g.resolveRef(depRef, node.Target.BundleName)
			if err != nil {
				return fmt.Errorf("failed to resolve dependency %s for target %s: %w", depRef, node.ID, err)
			}

			depNode, ok := g.Nodes[depID]
			if !ok {
				return fmt.Errorf("dependency not found: %s (referenced by %s)", depID, node.ID)
			}

			node.Deps = append(node.Deps, depNode)
			depNode.Dependents = append(depNode.Dependents, node)
		}
	}

	return nil
}

func (g *Graph) resolveRef(ref, currentBundle string) (string, error) {
	if strings.HasPrefix(ref, ":") {
		return currentBundle + ref, nil
	}

	parts := strings.Split(ref, ":")
	if len(parts) == 2 {
		return ref, nil
	}

	return "", fmt.Errorf("invalid target reference: %s", ref)
}

func (g *Graph) TopologicalSort() ([]*Node, error) {
	var sorted []*Node
	visited := make(map[string]bool)
	inStack := make(map[string]bool)

	var visit func(node *Node, path []string) error
	visit = func(node *Node, path []string) error {
		if inStack[node.ID] {
			cycle := append(path, node.ID)
			return fmt.Errorf("dependency cycle detected: %s", strings.Join(cycle, " -> "))
		}

		if visited[node.ID] {
			return nil
		}

		inStack[node.ID] = true
		path = append(path, node.ID)

		for _, dep := range node.Deps {
			if err := visit(dep, path); err != nil {
				return err
			}
		}

		inStack[node.ID] = false
		visited[node.ID] = true
		sorted = append(sorted, node)

		return nil
	}

	for _, node := range g.SortedNodes() {
		if err := visit(node, nil); err != nil {
			return nil, err
		}
	}

	return sorted, nil
}

func (g *Graph) Ancestors(id string) []*Node {
	return g.reachable(id, func(node *Node) []*Node { return node.Deps })
}

func (g *Graph) Descendants(id string) []*Node {
	return g.reachable(id, func(node *Node) []*Node { return node.Dependents })
}

func (g *Graph) reachable(id string, next func(*Node) []*Node) []*Node {
	var nodes []*Node
	visited := make(map[string]bool)

	var collect func(node *Node)
	collect = func(node *Node) {
		for _, neighbor := range next(node) {
			if !visited[neighbor.ID] {
				visited[neighbor.ID] = true
				nodes = append(nodes, neighbor)
				collect(neighbor)
			}
		}
	}

	if node, ok := g.Nodes[id]; ok {
		collect(node)
	}

	return nodes
}

func (g *Graph) SubgraphFor(ids []string) *Graph {
	var nodes []*Node
	for _, id := range ids {
		if node, ok := g.Nodes[id]; ok {
			nodes = append(nodes, node)
			nodes = append(nodes, g.Ancestors(id)...)
		}
	}
	return g.Subgraph(nodes)
}

func (g *Graph) Subgraph(nodes []*Node) *Graph {
	subgraph := NewGraph()
	for _, node := range nodes {
		subgraph.AddTarget(node.Target)
	}
	for _, node := range subgraph.SortedNodes() {
		for _, dep := range g.Nodes[node.ID].Deps {
			if subNode, ok := subgraph.Nodes[dep.ID]; ok {
				node.Deps = append(node.Deps, subNode)
				subNode.Dependents = append(subNode.Dependents, node)
			}
		}
	}
	return subgraph
}
