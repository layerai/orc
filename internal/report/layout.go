package report

import (
	"fmt"
	"sort"
	"strings"
)

// Graph layout sizes, in SVG user units.
const (
	boxWidth  = 300
	boxHeight = 26
	colGap    = 90
	rowGap    = 10
	margin    = 16

	// labelChars is how many characters of a label fit in a box.
	labelChars = 44
)

// layout is the node graph placed for drawing: one column per dependency
// depth, inputs on the left and deliverables on the right.
type layout struct {
	Width, Height int
	Boxes         []box
	Edges         []edge
}

type box struct {
	ID, Label, Title string
	Kind             string
	Status           Status
	X, Y             int
}

type edge struct {
	From, To string
	D        string
}

// sweeps is how many times rows are reordered to bring each node near its
// neighbors.
const sweeps = 6

func layoutGraph(nodes []*Node) layout {
	byID := map[string]*Node{}
	for _, n := range nodes {
		if n.Status != Retired {
			byID[n.ID] = n
		}
	}

	// A node's column is the length of the longest path to it from an input.
	// Nodes come in dependency order, so each node's deps are ranked first.
	rank := map[string]int{}
	columns := [][]string{}
	for _, n := range nodes {
		if _, ok := byID[n.ID]; !ok {
			continue
		}
		r := 0
		for _, dep := range n.Deps {
			if _, ok := byID[dep]; ok {
				r = max(r, rank[dep]+1)
			}
		}
		rank[n.ID] = r
		for len(columns) <= r {
			columns = append(columns, nil)
		}
		columns[r] = append(columns[r], n.ID)
	}

	dependents := map[string][]string{}
	for id, n := range byID {
		for _, dep := range n.Deps {
			if _, ok := byID[dep]; ok {
				dependents[dep] = append(dependents[dep], id)
			}
		}
	}

	pos := map[string]float64{}
	place := func(col []string) {
		for i, id := range col {
			pos[id] = float64(i)
		}
	}
	for _, col := range columns {
		place(col)
	}

	// Barycenter ordering: sort each column by the mean row of its
	// neighbors in the previous column, sweeping right, then left.
	reorder := func(col []string, neighbors func(string) []string) {
		center := map[string]float64{}
		for _, id := range col {
			sum, count := 0.0, 0
			for _, other := range neighbors(id) {
				sum += pos[other]
				count++
			}
			if count == 0 {
				center[id] = pos[id]
			} else {
				center[id] = sum / float64(count)
			}
		}
		sort.SliceStable(col, func(i, j int) bool { return center[col[i]] < center[col[j]] })
		place(col)
	}
	for i := range sweeps {
		if i%2 == 0 {
			for c := 1; c < len(columns); c++ {
				reorder(columns[c], func(id string) []string { return byID[id].Deps })
			}
		} else {
			for c := len(columns) - 2; c >= 0; c-- {
				reorder(columns[c], func(id string) []string { return dependents[id] })
			}
		}
	}

	rows := 0
	for _, col := range columns {
		rows = max(rows, len(col))
	}

	var l layout
	l.Width = 2*margin + len(columns)*boxWidth + max(len(columns)-1, 0)*colGap
	l.Height = 2*margin + rows*boxHeight + max(rows-1, 0)*rowGap

	xy := map[string][2]int{}
	for c, col := range columns {
		// Center each column against the tallest one.
		offset := (rows - len(col)) * (boxHeight + rowGap) / 2
		for i, id := range col {
			x := margin + c*(boxWidth+colGap)
			y := margin + offset + i*(boxHeight+rowGap)
			xy[id] = [2]int{x, y}

			n := byID[id]
			l.Boxes = append(l.Boxes, box{ID: id, Label: truncate(n.ID, labelChars), Title: n.ID, Kind: n.Kind, Status: n.Status, X: x, Y: y})
		}
	}

	for _, n := range nodes {
		to, ok := xy[n.ID]
		if !ok {
			continue
		}
		for _, dep := range n.Deps {
			from, ok := xy[dep]
			if !ok {
				continue
			}
			x1, y1 := from[0]+boxWidth, from[1]+boxHeight/2
			x2, y2 := to[0], to[1]+boxHeight/2
			mid := (x1 + x2) / 2
			l.Edges = append(l.Edges, edge{From: dep, To: n.ID, D: fmt.Sprintf("M%d %d C%d %d %d %d %d %d", x1, y1, mid, y1, mid, y2, x2, y2)})
		}
	}

	return l
}

// truncate shortens s to n characters, marking the cut with an ellipsis.
func truncate(s string, n int) string {
	runes := []rune(s)
	if len(runes) <= n {
		return s
	}

	return strings.TrimSpace(string(runes[:n-1])) + "…"
}
