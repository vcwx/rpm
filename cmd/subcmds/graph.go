package subcmds

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/vcwx/rpm/config"
	"github.com/vcwx/rpm/dag"

	"github.com/urfave/cli/v2"
)

func GraphCmd() *cli.Command {
	return &cli.Command{
		Name:      "graph",
		Usage:     "Print dependency graph for debugging",
		ArgsUsage: "[target]",
		Flags: []cli.Flag{
			&cli.StringFlag{
				Name:  "format",
				Value: "text",
				Usage: "Output format: text (default), json, dot",
			},
			&cli.BoolFlag{
				Name:  "reverse",
				Usage: "Show reverse dependencies (what depends on target)",
			},
		},
		Action: func(ctx *cli.Context) error {
			validator := newCmdValidator(ctx).
				useFirstArgument().
				allowFormat("text", "json", "dot").
				loadConfig().
				resolveGraph()
			if ctx.Args().Len() > 0 {
				validator = validator.resolveTargetRefs()
			}
			validation := validator.validate()
			if !validation.ok() {
				return cli.Exit(ValidationError(validation.errors()).Error(), 1)
			}

			format := validator.format
			reverse := ctx.Bool("reverse")

			cfg := validator.cfg
			graph := validator.graph

			var targetID string
			if len(validator.targetIds) > 0 {
				targetID = validator.targetIds[0]
			}

			output, err := formatGraph(format, cfg, graph, targetID, reverse)
			if err != nil {
				return err
			}
			_, err = fmt.Fprint(ctx.App.Writer, output)
			return err
		},
	}
}

func formatGraph(format string, cfg *config.Config, graph *dag.Graph, targetID string, reverse bool) (string, error) {
	switch format {
	case "json":
		return formatJSON(requestedGraph(graph, targetID, reverse))
	case "dot":
		return formatDot(requestedGraph(graph, targetID, reverse), reverse), nil
	default:
		return formatText(cfg, graph, targetID, reverse)
	}
}

func requestedGraph(graph *dag.Graph, targetID string, reverse bool) *dag.Graph {
	if targetID == "" {
		return graph
	}
	if reverse {
		return graph.Subgraph(append(graph.Descendants(targetID), graph.Nodes[targetID]))
	}
	return graph.SubgraphFor([]string{targetID})
}

func formatText(cfg *config.Config, graph *dag.Graph, targetID string, reverse bool) (string, error) {
	out := &strings.Builder{}
	fmt.Fprintln(out, "Bundles:")
	for _, name := range slices.Sorted(maps.Keys(cfg.Bundles())) {
		fmt.Fprintf(out, "  - %s\n", name)
	}
	fmt.Fprintln(out)

	if targetID != "" {
		node, ok := graph.Nodes[targetID]
		if !ok {
			return "", cli.Exit("error: target not found: "+targetID, 1)
		}

		fmt.Fprintf(out, "Target: %s\n", node.ID)
		if reverse {
			fmt.Fprintln(out, "Dependents:")
			writeNodeTree(out, graph.Descendants(node.ID), "  ")
		} else {
			fmt.Fprintln(out, "Dependencies:")
			writeNodeTree(out, node.Deps, "  ")
		}
		return out.String(), nil
	}

	fmt.Fprintln(out, "Targets:")
	for _, node := range graph.SortedNodes() {
		deps := make([]string, len(node.Deps))
		for i, d := range node.Deps {
			deps[i] = d.ID
		}
		if len(deps) > 0 {
			fmt.Fprintf(out, "  %s -> [%s]\n", node.ID, strings.Join(deps, ", "))
		} else {
			fmt.Fprintf(out, "  %s\n", node.ID)
		}
	}

	return out.String(), nil
}

func writeNodeTree(out *strings.Builder, nodes []*dag.Node, indent string) {
	for _, n := range nodes {
		fmt.Fprintf(out, "%s- %s\n", indent, n.ID)
	}
}

type GraphJSON struct {
	Nodes []NodeJSON `json:"nodes"`
	Edges []EdgeJSON `json:"edges"`
}

type NodeJSON struct {
	ID     string `json:"id"`
	Bundle string `json:"bundle"`
	Name   string `json:"name"`
}

type EdgeJSON struct {
	From string `json:"from"`
	To   string `json:"to"`
}

func formatJSON(graph *dag.Graph) (string, error) {
	output := GraphJSON{
		Nodes: make([]NodeJSON, 0, len(graph.Nodes)),
		Edges: make([]EdgeJSON, 0),
	}

	for _, node := range graph.SortedNodes() {
		parts := strings.Split(node.ID, ":")
		output.Nodes = append(output.Nodes, NodeJSON{
			ID:     node.ID,
			Bundle: parts[0],
			Name:   parts[1],
		})

		for _, dep := range node.Deps {
			output.Edges = append(output.Edges, EdgeJSON{
				From: node.ID,
				To:   dep.ID,
			})
		}
	}

	data, err := json.MarshalIndent(output, "", "  ")
	if err != nil {
		return "", err
	}

	return string(data) + "\n", nil
}

func formatDot(graph *dag.Graph, reverse bool) string {
	out := &strings.Builder{}
	fmt.Fprintln(out, "digraph rpm {")
	fmt.Fprintln(out, "  rankdir=LR;")

	for _, node := range graph.SortedNodes() {
		fmt.Fprintf(out, "  \"%s\";\n", node.ID)
		for _, dep := range node.Deps {
			if reverse {
				fmt.Fprintf(out, "  \"%s\" -> \"%s\";\n", dep.ID, node.ID)
			} else {
				fmt.Fprintf(out, "  \"%s\" -> \"%s\";\n", node.ID, dep.ID)
			}
		}
	}

	fmt.Fprintln(out, "}")
	return out.String()
}
