/**
 * [INPUT]: 依赖事件表头与行数据、go-runewidth
 * [OUTPUT]: 保留完整列、Unicode 对齐及写入错误的事件表格
 * [POS]: cmd/event 的终端输出
 * [PROTOCOL]: 变更时更新此头部，然后检查 AGENTS.md
 */

package cmd

import (
	"fmt"
	"io"
	"strconv"
	"strings"
	"unicode"

	"github.com/mattn/go-runewidth"
)

func writeEventTable(w io.Writer, headers []string, rows [][]string) error {
	type cell struct {
		text  string
		width int
	}
	cols := len(headers)
	widths := make([]int, cols)
	for col, header := range headers {
		widths[col] = len(header)
	}
	// Measure each cell once and retain its display text for the output pass.
	cells := make([]cell, len(rows)*cols)
	for rowIndex, row := range rows {
		if len(row) != cols {
			return fmt.Errorf("event table row has %d cells, expected %d", len(row), cols)
		}
		for col, value := range row {
			index := rowIndex*cols + col
			if rowIndex > 0 && rows[rowIndex-1][col] == value {
				cells[index] = cells[index-cols]
				continue
			}
			text, width := eventCell(value)
			cells[index] = cell{text, width}
			widths[col] = max(widths[col], width)
		}
	}
	var out strings.Builder
	lineBytes, maxWidth := 4, 0
	for _, width := range widths {
		lineBytes += width + 5
		maxWidth = max(maxWidth, width)
	}
	out.Grow(lineBytes * (len(rows) + 4))
	padding := strings.Repeat(" ", maxWidth)
	rule := strings.Repeat("─", maxWidth+2)
	border := func(start, joint, end string) {
		out.WriteString(start)
		for col, width := range widths {
			if col != 0 {
				out.WriteString(joint)
			}
			out.WriteString(rule[:(width+2)*len("─")])
		}
		out.WriteString(end)
	}
	border("┌", "┬", "┐\n")
	for col, header := range headers {
		extra := widths[col] - len(header)
		out.WriteString("│ ")
		out.WriteString(padding[:extra/2])
		out.WriteString(header)
		out.WriteString(padding[:extra-extra/2])
		out.WriteByte(' ')
	}
	out.WriteString("│\n")
	border("├", "┼", "┤\n")
	for i := range rows {
		for col, current := range cells[i*cols : (i+1)*cols] {
			out.WriteString("│ ")
			out.WriteString(current.text)
			out.WriteString(padding[:widths[col]-current.width])
			out.WriteByte(' ')
		}
		out.WriteString("│\n")
	}
	border("└", "┴", "┘\n")
	_, err := io.WriteString(w, out.String())
	return err
}

func eventCell(value string) (string, int) {
	for i := range len(value) {
		if ch := value[i]; ch < ' ' || ch >= 0x7f {
			text := eventDisplayText(value)
			return text, runewidth.StringWidth(text)
		}
	}
	return value, len(value)
}

func eventDisplayText(value string) string {
	if strings.IndexFunc(value, unicode.IsControl) < 0 {
		return value
	}
	quoted := strconv.Quote(value)
	return quoted[1 : len(quoted)-1]
}
