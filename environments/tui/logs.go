package envtui

import (
	"math"
	"strings"
)

const endOfLine = math.MaxInt

type logSource struct {
	count  int
	indent int
	line   func(index int) string
}

func (s logSource) text(from, to logPoint) string {
	var out strings.Builder
	for line := from.line; line <= to.line && line < s.count; line++ {
		cells := parseCells(s.line(line), math.MaxInt)
		start, end := 0, len(cells)
		if line == from.line {
			start = min(from.cell, len(cells))
		}
		if line == to.line && to.cell < len(cells) {
			end = to.cell + 1
		}
		if line > from.line {
			out.WriteByte('\n')
		}
		out.WriteString(plainText(cells[start:end]))
	}
	return out.String()
}

func (s logSource) tail(lines int) (string, int) {
	lines = min(lines, s.count)
	if lines == 0 {
		return "", 0
	}
	return s.text(logPoint{line: s.count - lines}, logPoint{line: s.count - 1, cell: endOfLine}), lines
}

type logPoint struct {
	line int
	cell int
}

func (p logPoint) before(other logPoint) bool {
	if p.line != other.line {
		return p.line < other.line
	}
	return p.cell < other.cell
}

type logRow struct {
	line    int
	start   int
	indent  int
	cells   []cell
	last    bool
	clipped bool
}

func (r logRow) point() logPoint {
	return logPoint{line: r.line, cell: r.start}
}

func (r logRow) pointAt(x int) logPoint {
	index := fitCells(r.cells, max(0, x-r.indent))
	if index < len(r.cells) {
		return logPoint{line: r.line, cell: r.start + index}
	}
	if r.last {
		return logPoint{line: r.line, cell: endOfLine}
	}
	return logPoint{line: r.line, cell: r.start + len(r.cells) - 1}
}

type logSelection struct {
	anchor   logPoint
	head     logPoint
	dragging bool
	active   bool
	resume   bool
}

func (s logSelection) bounds() (logPoint, logPoint) {
	if s.head.before(s.anchor) {
		return s.head, s.anchor
	}
	return s.anchor, s.head
}

func (s logSelection) within(row logRow) (int, int) {
	if !s.active {
		return 0, 0
	}
	from, to := s.bounds()
	if row.line < from.line || row.line > to.line {
		return 0, 0
	}
	start, end := 0, len(row.cells)
	if row.line == from.line {
		start = min(max(from.cell-row.start, 0), len(row.cells))
	}
	if row.line == to.line && to.cell-row.start < len(row.cells) {
		end = max(to.cell-row.start+1, 0)
	}
	return start, max(start, end)
}

type logPane struct {
	width     int
	height    int
	wrap      bool
	paused    bool
	top       logPoint
	selection logSelection
}

func (p *logPane) reset() {
	p.follow()
	p.selection = logSelection{}
}

func (p *logPane) follow() {
	p.paused = false
	p.selection.resume = false
}

func (p *logPane) pause(source logSource) {
	p.top = p.anchor(source)
	p.paused = true
}

func (p *logPane) scroll(source logSource, delta int) {
	current := p.anchor(source)
	next := p.offset(source, current, delta)
	if delta > 0 && !next.before(p.bottom(source)) {
		p.follow()
		return
	}
	if next != current {
		p.top = next
		p.paused = true
		p.selection.resume = false
	}
}

func (p *logPane) scrollToTop(source logSource) {
	if p.anchor(source) != (logPoint{}) {
		p.top = logPoint{}
		p.paused = true
	}
}

func (p logPane) anchor(source logSource) logPoint {
	bottom := p.bottom(source)
	if p.paused && p.top.before(bottom) {
		return p.top
	}
	return bottom
}

func (p logPane) bottom(source logSource) logPoint {
	if !p.wrap {
		return logPoint{line: max(0, source.count-p.height)}
	}
	remaining := p.height
	for line := source.count - 1; line >= 0; line-- {
		rows := p.rows(source, line)
		if len(rows) >= remaining {
			return rows[len(rows)-remaining].point()
		}
		remaining -= len(rows)
	}
	return logPoint{}
}

func (p logPane) offset(source logSource, from logPoint, delta int) logPoint {
	if source.count == 0 {
		return from
	}
	line := from.line
	rows := p.rows(source, line)
	index := rowContaining(rows, from.cell) + delta
	for index < 0 {
		if line == 0 {
			return logPoint{}
		}
		line--
		rows = p.rows(source, line)
		index += len(rows)
	}
	for index >= len(rows) {
		if line == source.count-1 {
			return rows[len(rows)-1].point()
		}
		index -= len(rows)
		line++
		rows = p.rows(source, line)
	}
	return rows[index].point()
}

func (p logPane) rows(source logSource, line int) []logRow {
	if !p.wrap {
		cells := parseCells(source.line(line), p.width+1)
		visible := fitCells(cells, p.width)
		if visible == len(cells) {
			return []logRow{{line: line, cells: cells, last: true}}
		}
		return []logRow{{line: line, cells: cells[:fitCells(cells, p.width-1)], last: true, clipped: true}}
	}

	indent := source.indent
	if indent > p.width/2 {
		indent = 0
	}
	cells := parseCells(source.line(line), math.MaxInt)
	size := fitCells(cells, p.width)
	rows := []logRow{{line: line, cells: cells[:size]}}
	for start := size; start < len(cells); start += size {
		size = max(1, fitCells(cells[start:], p.width-indent))
		rows = append(rows, logRow{line: line, start: start, indent: indent, cells: cells[start : start+size]})
	}
	rows[len(rows)-1].last = true
	return rows
}

func rowContaining(rows []logRow, cell int) int {
	for i := len(rows) - 1; i > 0; i-- {
		if rows[i].start <= cell {
			return i
		}
	}
	return 0
}

func (p logPane) visible(source logSource) []logRow {
	top := p.anchor(source)
	visible := make([]logRow, 0, p.height)
	for line := top.line; line < source.count && len(visible) < p.height; line++ {
		rows := p.rows(source, line)
		if line == top.line {
			rows = rows[rowContaining(rows, top.cell):]
		}
		visible = append(visible, rows...)
	}
	return visible[:min(len(visible), p.height)]
}

func (p logPane) render(source logSource, t *theme) []string {
	rows := p.visible(source)
	lines := make([]string, len(rows))
	for i, row := range rows {
		start, end := p.selection.within(row)
		line := strings.Repeat(" ", row.indent) + renderCells(row.cells[:start])
		if end > start {
			line += t.selection.Render(displayText(row.cells[start:end]))
		}
		line += renderCells(row.cells[end:])
		if row.clipped {
			line += t.muted.Render("…")
		}
		lines[i] = line
	}
	return lines
}

func (p logPane) pointAt(source logSource, x, y int) logPoint {
	rows := p.visible(source)
	if len(rows) == 0 {
		return logPoint{}
	}
	if y >= len(rows) {
		return logPoint{line: rows[len(rows)-1].line, cell: endOfLine}
	}
	return rows[max(0, y)].pointAt(x)
}

func (p *logPane) press(source logSource, x, y int) {
	p.selection = logSelection{anchor: p.pointAt(source, x, y), dragging: true}
}

func (p *logPane) drag(source logSource, x, y int) {
	if !p.selection.active {
		p.selection.active = true
		p.selection.resume = !p.paused
		p.pause(source)
	}
	p.selection.head = p.pointAt(source, x, y)
}

func (p *logPane) release() {
	if p.selection.resume {
		p.follow()
	}
	p.selection.dragging = false
}

func (p logPane) selectedText(source logSource) string {
	if !p.selection.active {
		return ""
	}
	from, to := p.selection.bounds()
	return source.text(from, to)
}

func (p logPane) linesBelow(source logSource) int {
	rows := p.visible(source)
	if len(rows) == 0 {
		return 0
	}
	return source.count - 1 - rows[len(rows)-1].line
}
