package graph

import (
	"fmt"

	"db-seed/pkg/db"
)

// DependencyGraph represents the table relationship graph.
type DependencyGraph struct {
	Tables map[string]*db.Table
}

// NewGraph creates a new DependencyGraph.
func NewGraph(tables map[string]*db.Table) *DependencyGraph {
	return &DependencyGraph{Tables: tables}
}

// Edge represents an edge in the dependency graph (Parent -> Child).
type Edge struct {
	From string        // Parent Table (ToTable)
	To   string        // Child Table (FromTable)
	FK   db.ForeignKey // FK metadata
}

// Sort performs a topological sort on the database tables using Kahn's algorithm.
// If circular dependencies are found, it attempts to resolve them by ignoring
// nullable foreign key edges.
func (g *DependencyGraph) Sort() ([]string, error) {
	// Gather edges from the table metadata
	var edges []Edge
	for _, table := range g.Tables {
		seenParents := make(map[string]bool)
		for _, fk := range table.ForeignKeys {
			if fk.ToTable == fk.FromTable {
				continue // Ignore self-references (handled inside the table generator)
			}
			// Avoid duplicate edges between same tables for sorting purposes
			if seenParents[fk.ToTable] {
				continue
			}
			seenParents[fk.ToTable] = true
			edges = append(edges, Edge{
				From: fk.ToTable,
				To:   fk.FromTable,
				FK:   fk,
			})
		}
	}

	// Run Kahn's algorithm helper
	runKahn := func(activeEdges []Edge) ([]string, bool, []string) {
		inDegree := make(map[string]int)
		adj := make(map[string][]string)
		
		for name := range g.Tables {
			inDegree[name] = 0
			adj[name] = []string{}
		}

		for _, e := range activeEdges {
			adj[e.From] = append(adj[e.From], e.To)
			inDegree[e.To]++
		}

		// Enqueue nodes with in-degree 0
		var queue []string
		for name, deg := range inDegree {
			if deg == 0 {
				queue = append(queue, name)
			}
		}

		var order []string
		for len(queue) > 0 {
			u := queue[0]
			queue = queue[1:]
			order = append(order, u)

			for _, v := range adj[u] {
				inDegree[v]--
				if inDegree[v] == 0 {
					queue = append(queue, v)
				}
			}
		}

		if len(order) == len(g.Tables) {
			return order, true, nil
		}

		// Find unvisited nodes (part of cycle)
		visited := make(map[string]bool)
		for _, name := range order {
			visited[name] = true
		}
		var unvisited []string
		for name := range g.Tables {
			if !visited[name] {
				unvisited = append(unvisited, name)
			}
		}

		return nil, false, unvisited
	}

	// 1. Initial attempt
	order, success, unvisited := runKahn(edges)
	if success {
		return order, nil
	}

	// 2. Cycle-breaker mechanism
	// Identify if any edge within the cycle has a nullable foreign key column.
	unvisitedMap := make(map[string]bool)
	for _, u := range unvisited {
		unvisitedMap[u] = true
	}

	for i, e := range edges {
		// Only consider edges where both sides are in the cycle
		if !unvisitedMap[e.From] || !unvisitedMap[e.To] {
			continue
		}

		// Find the column definition in the child table to check nullability
		childTable := g.Tables[e.To]
		var isNullable bool
		for _, col := range childTable.Columns {
			if col.Name == e.FK.FromColumn {
				isNullable = col.IsNullable
				break
			}
		}

		if isNullable {
			// Try running Kahn without this nullable edge
			testEdges := append([]Edge{}, edges[:i]...)
			testEdges = append(testEdges, edges[i+1:]...)

			testOrder, ok, _ := runKahn(testEdges)
			if ok {
				fmt.Printf("[WARN] Circular dependency detected. Cycle broken by ignoring nullable foreign key: %s.%s -> %s.%s\n",
					e.To, e.FK.FromColumn, e.From, e.FK.ToColumn)
				return testOrder, nil
			}
		}
	}

	return nil, fmt.Errorf("circular dependency detected in tables: %v, could not be resolved due to non-nullable constraints in cycle path", unvisited)
}
