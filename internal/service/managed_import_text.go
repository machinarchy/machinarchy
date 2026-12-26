package service

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

const (
	maxChangedLines = 200
	maxChangedLine  = 400
	// maxComparedCells bounds the work of comparing two texts.
	maxComparedCells = 4_000_000
)

type itemText struct {
	id    string
	lines []string
}

// itemTexts writes the items of a configuration as lines, so that a change in
// the middle of a file's content is one line and not the whole content.
func itemTexts(parsed *resource.ParsedConfiguration) ([]itemText, error) {
	texts := make([]itemText, len(parsed.Document.Items))
	for i, item := range parsed.Document.Items {
		lines, err := valueLines(item)
		if err != nil {
			return nil, err
		}
		texts[i] = itemText{item.ID, lines}
	}
	return texts, nil
}

func allLines(texts []itemText) []string {
	var lines []string
	for _, text := range texts {
		lines = append(lines, text.lines...)
	}
	return lines
}

// changedItems names the items that are new, gone or different.
func changedItems(before, after []itemText) []string {
	had := make(map[string][]string, len(before))
	for _, text := range before {
		had[text.id] = text.lines
	}
	var ids []string
	for _, text := range after {
		old, there := had[text.id]
		if !there || !slices.Equal(old, text.lines) {
			ids = append(ids, text.id)
		}
		delete(had, text.id)
	}
	for _, text := range before {
		if _, gone := had[text.id]; gone {
			ids = append(ids, text.id)
		}
	}
	return ids
}

// valueLines writes a value as lines that look like YAML.
func valueLines(value any) ([]string, error) {
	raw, err := json.Marshal(value)
	if err != nil {
		return nil, fmt.Errorf("compare: %w", err)
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	var plain any
	if err := decoder.Decode(&plain); err != nil {
		return nil, fmt.Errorf("compare: %w", err)
	}
	return appendValue(nil, "", "", plain), nil
}

// appendValue writes value after head, and what belongs under it with indent.
func appendValue(lines []string, head, indent string, value any) []string {
	switch value := value.(type) {
	case map[string]any:
		if head != "" {
			lines = append(lines, head)
		}
		for _, key := range slices.Sorted(maps.Keys(value)) {
			lines = appendValue(lines, indent+key+":", indent+"  ", value[key])
		}
		return lines
	case []any:
		lines = append(lines, head)
		for _, one := range value {
			lines = appendValue(lines, indent+"-", indent+"  ", one)
		}
		return lines
	case string:
		if !strings.Contains(value, "\n") {
			return append(lines, head+" "+value)
		}
		lines = append(lines, head+" |")
		for line := range strings.SplitSeq(value, "\n") {
			lines = append(lines, indent+line)
		}
		return lines
	default:
		return append(lines, fmt.Sprint(head, " ", value))
	}
}

// changedLines gives the lines that went ("-") and came ("+"). cut says that
// there are more.
func changedLines(before, after []string) (changes []string, cut bool) {
	for len(before) > 0 && len(after) > 0 && before[0] == after[0] {
		before, after = before[1:], after[1:]
	}
	for len(before) > 0 && len(after) > 0 && before[len(before)-1] == after[len(after)-1] {
		before, after = before[:len(before)-1], after[:len(after)-1]
	}
	add := func(sign, line string) {
		if len(changes) == maxChangedLines {
			cut = true
			return
		}
		if short := []rune(line); len(short) > maxChangedLine {
			line = string(short[:maxChangedLine]) + "…"
		}
		changes = append(changes, sign+line)
	}
	if len(before)*len(after) > maxComparedCells {
		for _, line := range before {
			add("-", line)
		}
		for _, line := range after {
			add("+", line)
		}
		return changes, cut
	}
	// common[i][j] is the length of the longest common part of before[i:] and
	// after[j:].
	width := len(after) + 1
	common := make([]int32, (len(before)+1)*width)
	for i := len(before) - 1; i >= 0; i-- {
		for j := len(after) - 1; j >= 0; j-- {
			if before[i] == after[j] {
				common[i*width+j] = common[(i+1)*width+j+1] + 1
			} else {
				common[i*width+j] = max(common[(i+1)*width+j], common[i*width+j+1])
			}
		}
	}
	i, j := 0, 0
	for i < len(before) || j < len(after) {
		switch {
		case i < len(before) && j < len(after) && before[i] == after[j]:
			i, j = i+1, j+1
		case j == len(after) || i < len(before) && common[(i+1)*width+j] >= common[i*width+j+1]:
			add("-", before[i])
			i++
		default:
			add("+", after[j])
			j++
		}
	}
	return changes, cut
}

func countItems(n int) string {
	if n == 1 {
		return "1 item"
	}
	return fmt.Sprintf("%d items", n)
}
