package envtui

import (
	"strings"

	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/cellbuf"
)

const tabWidth = 8

type cell struct {
	text  string
	width int
	style cellbuf.Style
}

func overwriteCarriageReturns(line string) string {
	line = strings.TrimRight(line, "\r")
	return line[strings.LastIndexByte(line, '\r')+1:]
}

func parseCells(line string, maxWidth int) []cell {
	cells := make([]cell, 0, min(len(line), maxWidth))
	parser := ansi.GetParser()
	defer ansi.PutParser(parser)

	var pen cellbuf.Style
	var state byte
	column := 0
	for len(line) > 0 && column < maxWidth {
		sequence, width, size, next := ansi.DecodeSequence(line, state, parser)
		line, state = line[size:], next
		switch {
		case sequence == "\t":
			width = tabWidth - column%tabWidth
		case width == 0:
			if ansi.HasCsiPrefix(sequence) && parser.Command() == 'm' {
				cellbuf.ReadStyle(parser.Params(), &pen)
			}
			continue
		}
		cells = append(cells, cell{text: sequence, width: width, style: pen})
		column += width
	}
	return cells
}

func renderCells(cells []cell) string {
	var out strings.Builder
	var pen cellbuf.Style
	for _, c := range cells {
		if !c.style.Equal(&pen) {
			out.WriteString(c.style.DiffSequence(pen))
			pen = c.style
		}
		out.WriteString(c.display())
	}
	if !pen.Empty() {
		out.WriteString(ansi.ResetStyle)
	}
	return out.String()
}

func (c cell) display() string {
	if c.text == "\t" {
		return strings.Repeat(" ", c.width)
	}
	return c.text
}

func displayText(cells []cell) string {
	var out strings.Builder
	for _, c := range cells {
		out.WriteString(c.display())
	}
	return out.String()
}

func plainText(cells []cell) string {
	var out strings.Builder
	for _, c := range cells {
		out.WriteString(c.text)
	}
	return out.String()
}

func fitCells(cells []cell, width int) int {
	used := 0
	for i, c := range cells {
		used += c.width
		if used > width {
			return i
		}
	}
	return len(cells)
}
