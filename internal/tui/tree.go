package tui

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/x/ansi"
)

type treeNode struct {
	Focused  bool
	Marker   string
	Label    string
	Metadata []string
	Children []treeNode
}

type treeOptions struct {
	Controls bool
	Width    int
}

const treeMetadataMinWidth = 48

func highlightLine(line string, width int) string {
	contentWidth := width
	if contentWidth > 0 {
		contentWidth = max(1, contentWidth-2)
		line = fitLine(line, contentWidth)
		line += strings.Repeat(" ", max(0, contentWidth-ansi.StringWidth(line)))
	}
	return styFocusBar.Render("│") + " " + line
}

func renderTree(nodes []treeNode, options treeOptions) []string {
	var lines []string
	var walk func([]treeNode, string)
	walk = func(level []treeNode, prefix string) {
		for index, node := range level {
			last := index == len(level)-1
			branch, childPrefix := "├─", prefix+"│  "
			if last {
				branch, childPrefix = "└─", prefix+"   "
			}
			content := styDim.Render(prefix+branch) + " "
			if options.Controls && node.Marker != "" {
				content += node.Marker + " "
			}
			content += node.Label
			line := content
			lineWidth := options.Width
			if options.Controls && lineWidth > 0 {
				lineWidth = max(1, lineWidth-2)
			}
			if metadata := treeMetadata(node.Metadata...); metadata != "" &&
				(lineWidth == 0 || lineWidth >= treeMetadataMinWidth) {
				if lineWidth > 0 {
					metadataWidth := ansi.StringWidth(metadata)
					contentBudget := max(1, lineWidth-metadataWidth-2)
					content = fitLine(content, contentBudget)
					gap := max(2, lineWidth-ansi.StringWidth(content)-metadataWidth)
					line = content + strings.Repeat(" ", gap) + metadata
				} else {
					line += "  " + metadata
				}
			}
			if options.Controls {
				if node.Focused {
					line = highlightLine(line, options.Width)
				} else {
					line = "  " + line
				}
			}
			lines = append(lines, line)
			walk(node.Children, childPrefix)
		}
	}
	walk(nodes, "")
	return lines
}

func treeMetadata(parts ...string) string {
	var visible []string
	for _, part := range parts {
		if part != "" {
			visible = append(visible, part)
		}
	}
	return strings.Join(visible, styDim.Render(" · "))
}

func treeCount(count int, singular string) string {
	label := singular
	if count != 1 {
		label += "s"
	}
	return styTreeMeta.Render(fmt.Sprintf("%d %s", count, label))
}

func treeNeutral(text string) string  { return styTreeMeta.Render(text) }
func treeLive(text string) string     { return styTreeLive.Render(text) }
func treeAdded(text string) string    { return styTreeAdd.Render(text) }
func treeExpanded(text string) string { return styWarn.Italic(true).Render(text) }
func treeMissing(text string) string  { return styTreeMiss.Render(text) }
func treeWarning(text string) string  { return styTreeWarn.Render("! " + text) }

type hintItem struct {
	Key   string
	Label string
}

func renderHints(items ...hintItem) string {
	parts := make([]string, 0, len(items))
	for _, item := range items {
		parts = append(parts, styTitle.Bold(true).Render(item.Key)+" "+styDim.Render(item.Label))
	}
	return strings.Join(parts, styDim.Render("   ·   "))
}

// hintGroup is one cluster of keys that do related work — moving, selecting,
// capturing, restoring.
type hintGroup struct {
	Title string
	Items []hintItem
}

const hintGroupGap = "    "

// renderHintGroups lays hint groups out as side-by-side vertical grids.
//
// A single run of every binding is unreadable once a view has ten of them, and
// the previous answer — a shortened list below some width — hid the very key
// the reader was looking for. Grouping by action instead means the reader scans
// one short column, and narrowing the terminal only wraps groups onto further
// rows. No binding is ever dropped.
func renderHintGroups(width int, groups ...hintGroup) string {
	blocks := make([][]string, 0, len(groups))
	widths := make([]int, 0, len(groups))
	for _, group := range groups {
		if len(group.Items) == 0 {
			continue
		}
		keyWidth := 0
		for _, item := range group.Items {
			keyWidth = max(keyWidth, ansi.StringWidth(item.Key))
		}
		block := []string{styDim.Bold(true).Render(group.Title)}
		blockWidth := ansi.StringWidth(group.Title)
		for _, item := range group.Items {
			key := item.Key + strings.Repeat(" ", keyWidth-ansi.StringWidth(item.Key))
			line := styTitle.Bold(true).Render(key) + " " + styDim.Render(item.Label)
			block = append(block, line)
			blockWidth = max(blockWidth, keyWidth+1+ansi.StringWidth(item.Label))
		}
		blocks = append(blocks, block)
		widths = append(widths, blockWidth)
	}
	if len(blocks) == 0 {
		return ""
	}

	gap := ansi.StringWidth(hintGroupGap)
	var rows []string
	for start := 0; start < len(blocks); {
		// Always take at least one group, so a column wider than the terminal
		// overflows rather than vanishing.
		end, used := start+1, widths[start]
		for end < len(blocks) && used+gap+widths[end] <= width {
			used += gap + widths[end]
			end++
		}
		rows = append(rows, renderHintRow(blocks[start:end], widths[start:end]))
		start = end
	}
	return strings.Join(rows, "\n")
}

func renderHintRow(blocks [][]string, widths []int) string {
	height := 0
	for _, block := range blocks {
		height = max(height, len(block))
	}
	lines := make([]string, height)
	for row := range height {
		var b strings.Builder
		for index, block := range blocks {
			if index > 0 {
				b.WriteString(hintGroupGap)
			}
			cell := ""
			if row < len(block) {
				cell = block[row]
			}
			b.WriteString(cell)
			// The last column needs no padding, and skipping it keeps the
			// footer from carrying trailing whitespace into the frame.
			if index+1 < len(blocks) {
				b.WriteString(strings.Repeat(" ", max(0, widths[index]-ansi.StringWidth(cell))))
			}
		}
		lines[row] = strings.TrimRight(b.String(), " ")
	}
	return strings.Join(lines, "\n")
}
