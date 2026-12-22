package dag

import (
	"path/filepath"
	"slices"
	"strings"

	"github.com/vcwx/rpm/glob"
	"github.com/vcwx/rpm/models"
)

type Selector struct {
	graph    *Graph
	repoRoot string
}

func NewSelector(graph *Graph, repoRoot string) *Selector {
	return &Selector{
		graph:    graph,
		repoRoot: repoRoot,
	}
}

func (s *Selector) SelectBySuffix(suffix string) []*Node {
	var selected []*Node
	for _, node := range s.graph.SortedNodes() {
		if strings.HasSuffix(node.Target.Name, suffix) {
			selected = append(selected, node)
		}
	}
	return selected
}

func (s *Selector) SelectByBundleWithSuffix(bundleName, suffix string) []*Node {
	var selected []*Node
	prefix := bundleName + ":"
	for _, node := range s.graph.SortedNodes() {
		if strings.HasPrefix(node.ID, prefix) && strings.HasSuffix(node.Target.Name, suffix) {
			selected = append(selected, node)
		}
	}
	return selected
}

func (s *Selector) ResolveTargetRefs(refs []string, suffix string) []string {
	var resolved []string
	for _, ref := range refs {
		if bundleName, targetName, ok := strings.Cut(ref, ":"); ok {
			if bundleName == "" || targetName == "" || strings.Contains(targetName, ":") {
				resolved = append(resolved, ref)
				continue
			}
			if !strings.HasSuffix(targetName, suffix) {
				candidate := bundleName + ":" + targetName + suffix
				if _, ok := s.graph.Nodes[candidate]; ok {
					resolved = append(resolved, candidate)
					continue
				}
			}
			resolved = append(resolved, ref)
		} else {
			nodes := s.SelectByBundleWithSuffix(ref, suffix)
			if len(nodes) > 0 {
				for _, node := range nodes {
					resolved = append(resolved, node.ID)
				}
			} else {
				resolved = append(resolved, ref)
			}
		}
	}
	return resolved
}

func (s *Selector) SelectAffected(changedFiles []string) []*Node {
	affected := NewGraph()

	for _, node := range s.graph.SortedNodes() {
		if s.isAffected(node.Target, changedFiles) {
			affected.Nodes[node.ID] = node
			for _, desc := range s.graph.Descendants(node.ID) {
				affected.Nodes[desc.ID] = desc
			}
		}
	}

	return affected.SortedNodes()
}

func (s *Selector) isAffected(target *models.Target, changedFiles []string) bool {
	bundleRoot := filepath.Join(s.repoRoot, target.BundlePath)
	if slices.Contains(changedFiles, filepath.Join(bundleRoot, "rpm.yml")) {
		return true
	}

	outputs := glob.ResolveOutputs(s.repoRoot, bundleRoot, target.Out)

	for _, pattern := range target.In {
		fullPattern := glob.Resolve(s.repoRoot, bundleRoot, pattern)
		for _, changed := range changedFiles {
			if glob.MatchInput(fullPattern, outputs, changed) {
				return true
			}
		}
	}

	return false
}

type TargetNotFoundError struct {
	ID string
}

func (e *TargetNotFoundError) Error() string {
	return "dependency not found: " + e.ID
}
