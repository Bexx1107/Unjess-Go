package tools

import (
	"fmt"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

// ComputeUnifiedDiff generates a clean unified diff and additions/deletions counts.
func ComputeUnifiedDiff(relPath, oldContent, newContent string) (string, int, int) {
	if oldContent == newContent {
		return "", 0, 0
	}

	relSlash := filepath.ToSlash(relPath)
	oldLines := splitLines(oldContent)
	newLines := splitLines(newContent)

	if len(oldLines) == 0 {
		var sb strings.Builder
		sb.WriteString(fmt.Sprintf("--- /dev/null\n+++ b/%s\n", relSlash))
		sb.WriteString(fmt.Sprintf("@@ -0,0 +1,%d @@\n", len(newLines)))
		for _, l := range newLines {
			sb.WriteString("+" + l + "\n")
		}
		return sb.String(), len(newLines), 0
	}

	if len(newLines) == 0 {
		var sb strings.Builder
		sb.WriteString(fmt.Sprintf("--- a/%s\n+++ /dev/null\n", relSlash))
		sb.WriteString(fmt.Sprintf("@@ -1,%d +0,0 @@\n", len(oldLines)))
		for _, l := range oldLines {
			sb.WriteString("-" + l + "\n")
		}
		return sb.String(), 0, len(oldLines)
	}

	edits := myersDiff(oldLines, newLines)
	hunks := buildHunks(edits, 3)
	if len(hunks) == 0 {
		return "", 0, 0
	}

	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("--- a/%s\n+++ b/%s\n", relSlash, relSlash))

	additions := 0
	deletions := 0

	for _, h := range hunks {
		sb.WriteString(fmt.Sprintf("@@ -%s +%s @@\n",
			formatRange(h.oldStart, h.oldCount),
			formatRange(h.newStart, h.newCount)))
		for _, line := range h.lines {
			sb.WriteString(line.prefix + line.text + "\n")
			if line.prefix == "+" {
				additions++
			} else if line.prefix == "-" {
				deletions++
			}
		}
	}

	return sb.String(), additions, deletions
}

type diffOp int

type diffEdit struct {
	op   diffOp
	text string
}

const (
	// Caps protect against OOM/hangs when diffing huge rewritten files.
	maxMyersEditDistance = 256
	maxMyersMiddleLines  = 1500
)

func myersDiff(a, b []string) []diffEdit {
	n := len(a)
	m := len(b)
	if n+m == 0 {
		return nil
	}

	// Trim common prefix and suffix first so small edits in huge files stay O(changed lines).
	prefix := 0
	for prefix < n && prefix < m && a[prefix] == b[prefix] {
		prefix++
	}
	suffix := 0
	for suffix < n-prefix && suffix < m-prefix && a[n-1-suffix] == b[m-1-suffix] {
		suffix++
	}

	midA := a[prefix : n-suffix]
	midB := b[prefix : m-suffix]

	var midEdits []diffEdit
	if len(midA) == 0 && len(midB) == 0 {
		midEdits = nil
	} else if len(midA) == 0 {
		midEdits = make([]diffEdit, len(midB))
		for i, line := range midB {
			midEdits[i] = diffEdit{op: opInsert, text: line}
		}
	} else if len(midB) == 0 {
		midEdits = make([]diffEdit, len(midA))
		for i, line := range midA {
			midEdits[i] = diffEdit{op: opDelete, text: line}
		}
	} else if len(midA)+len(midB) > maxMyersMiddleLines {
		midEdits = fallbackReplaceDiff(midA, midB)
	} else {
		midEdits = myersDiffBounded(midA, midB, maxMyersEditDistance)
	}

	edits := make([]diffEdit, 0, prefix+len(midEdits)+suffix)
	for i := 0; i < prefix; i++ {
		edits = append(edits, diffEdit{op: opEqual, text: a[i]})
	}
	edits = append(edits, midEdits...)
	for i := n - suffix; i < n; i++ {
		edits = append(edits, diffEdit{op: opEqual, text: a[i]})
	}
	return edits
}

func fallbackReplaceDiff(a, b []string) []diffEdit {
	edits := make([]diffEdit, 0, len(a)+len(b))
	for _, line := range a {
		edits = append(edits, diffEdit{op: opDelete, text: line})
	}
	for _, line := range b {
		edits = append(edits, diffEdit{op: opInsert, text: line})
	}
	return edits
}

func myersDiffBounded(a, b []string, maxD int) []diffEdit {
	n := len(a)
	m := len(b)
	maxSteps := n + m
	if maxSteps == 0 {
		return nil
	}
	if maxD <= 0 || maxD > maxSteps {
		maxD = maxSteps
	}

	v := make([]int, 2*maxSteps+1)
	offset := maxSteps
	trace := make([][]int, 0, min(maxSteps, maxD)+1)

	v[offset+1] = 0

	found := false
	for d := 0; d <= maxD; d++ {
		vCopy := make([]int, len(v))
		copy(vCopy, v)

		for k := -d; k <= d; k += 2 {
			var x int
			if k == -d || (k != d && v[offset+k-1] < v[offset+k+1]) {
				x = v[offset+k+1]
			} else {
				x = v[offset+k-1] + 1
			}
			y := x - k

			for x < n && y < m && a[x] == b[y] {
				x++
				y++
			}

			vCopy[offset+k] = x

			if x >= n && y >= m {
				trace = append(trace, vCopy)
				found = true
				break
			}
		}

		if found {
			break
		}
		trace = append(trace, vCopy)
		copy(v, vCopy)
	}

	if !found {
		return fallbackReplaceDiff(a, b)
	}

	// Backtrack
	edits := make([]diffEdit, 0, maxSteps)
	x := n
	y := m

	for d := len(trace) - 1; d > 0; d-- {
		k := x - y
		prevV := trace[d-1]

		var prevK int
		if k == -d || (k != d && prevV[offset+k-1] < prevV[offset+k+1]) {
			prevK = k + 1
		} else {
			prevK = k - 1
		}

		prevX := prevV[offset+prevK]
		prevY := prevX - prevK

		for x > prevX && y > prevY {
			edits = append(edits, diffEdit{op: opEqual, text: a[x-1]})
			x--
			y--
		}

		if d > 0 {
			if x == prevX {
				edits = append(edits, diffEdit{op: opInsert, text: b[prevY]})
				y--
			} else if y == prevY {
				edits = append(edits, diffEdit{op: opDelete, text: a[prevX]})
				x--
			}
		}
	}

	for x > 0 && y > 0 {
		edits = append(edits, diffEdit{op: opEqual, text: a[x-1]})
		x--
		y--
	}
	for x > 0 {
		edits = append(edits, diffEdit{op: opDelete, text: a[x-1]})
		x--
	}
	for y > 0 {
		edits = append(edits, diffEdit{op: opInsert, text: b[y-1]})
		y--
	}

	for i, j := 0, len(edits)-1; i < j; i, j = i+1, j-1 {
		edits[i], edits[j] = edits[j], edits[i]
	}

	return edits
}

type diffLine struct {
	prefix string
	text   string
}

type diffHunk struct {
	oldStart int
	oldCount int
	newStart int
	newCount int
	lines    []diffLine
}

func buildHunks(edits []diffEdit, contextLines int) []diffHunk {
	var changeIndices []int
	for idx, e := range edits {
		if e.op != opEqual {
			changeIndices = append(changeIndices, idx)
		}
	}

	if len(changeIndices) == 0 {
		return nil
	}

	type editRange struct {
		start int
		end   int
	}

	var ranges []editRange
	current := editRange{
		start: max(0, changeIndices[0]-contextLines),
		end:   min(len(edits)-1, changeIndices[0]+contextLines),
	}

	for _, idx := range changeIndices[1:] {
		rangeStart := max(0, idx-contextLines)
		rangeEnd := min(len(edits)-1, idx+contextLines)

		if rangeStart <= current.end+1 {
			current.end = rangeEnd
		} else {
			ranges = append(ranges, current)
			current = editRange{start: rangeStart, end: rangeEnd}
		}
	}
	ranges = append(ranges, current)

	var hunks []diffHunk

	for _, r := range ranges {
		oldStart := 1
		newStart := 1
		for i := 0; i < r.start; i++ {
			if edits[i].op == opEqual || edits[i].op == opDelete {
				oldStart++
			}
			if edits[i].op == opEqual || edits[i].op == opInsert {
				newStart++
			}
		}

		oldCount := 0
		newCount := 0
		var hLines []diffLine

		for i := r.start; i <= r.end; i++ {
			e := edits[i]
			switch e.op {
			case opEqual:
				oldCount++
				newCount++
				hLines = append(hLines, diffLine{prefix: " ", text: e.text})
			case opDelete:
				oldCount++
				hLines = append(hLines, diffLine{prefix: "-", text: e.text})
			case opInsert:
				newCount++
				hLines = append(hLines, diffLine{prefix: "+", text: e.text})
			}
		}

		hunks = append(hunks, diffHunk{
			oldStart: oldStart,
			oldCount: oldCount,
			newStart: newStart,
			newCount: newCount,
			lines:    hLines,
		})
	}

	return hunks
}

func formatRange(start, count int) string {
	if count == 0 {
		return fmt.Sprintf("%d,0", start)
	}
	if count == 1 {
		return fmt.Sprintf("%d", start)
	}
	return fmt.Sprintf("%d,%d", start, count)
}

var readFileLinePrefixRe = regexp.MustCompile(`^\s*\d+:\s?(.*)$`)

// stripReadFileLinePrefixes removes accidental `123: ` line number prefixes copied from read_file output.
// It only strips prefixes if every non-empty line in the block starts with a line number prefix.
func stripReadFileLinePrefixes(s string) (string, bool) {
	lines := strings.Split(s, "\n")
	nonEmpty := 0
	matched := 0
	stripped := make([]string, len(lines))
	for i, l := range lines {
		if strings.TrimSpace(l) == "" {
			stripped[i] = l
			continue
		}
		nonEmpty++
		if m := readFileLinePrefixRe.FindStringSubmatch(l); len(m) == 2 {
			matched++
			stripped[i] = m[1]
		} else {
			stripped[i] = l
		}
	}
	if nonEmpty > 0 && matched == nonEmpty {
		return strings.Join(stripped, "\n"), true
	}
	return s, false
}

func leadingWhitespace(s string) string {
	for i, r := range s {
		if r != ' ' && r != '\t' {
			return s[:i]
		}
	}
	return s
}

func shiftReplacementIndentation(repLines, targetLines []string, matchedOldFirstLine string) []string {
	var firstTargetLine string
	for _, l := range targetLines {
		if strings.TrimSpace(l) != "" {
			firstTargetLine = l
			break
		}
	}
	actualIndent := leadingWhitespace(matchedOldFirstLine)
	targetIndent := leadingWhitespace(firstTargetLine)
	if actualIndent == targetIndent {
		return repLines
	}

	out := make([]string, len(repLines))
	for i, l := range repLines {
		if strings.TrimSpace(l) == "" {
			out[i] = l
			continue
		}
		if targetIndent != "" && strings.HasPrefix(l, targetIndent) {
			out[i] = actualIndent + strings.TrimPrefix(l, targetIndent)
		} else if targetIndent == "" {
			out[i] = actualIndent + l
		} else {
			// Compute relative offset in spaces
			lIndent := leadingWhitespace(l)
			extra := ""
			if len(lIndent) > len(targetIndent) {
				extra = lIndent[len(targetIndent):]
			}
			out[i] = actualIndent + extra + strings.TrimLeft(l, " \t")
		}
	}
	return out
}

func findOccurrenceLineNumbers(content, target string) string {
	var lineNums []string
	offset := 0
	for {
		idx := strings.Index(content[offset:], target)
		if idx == -1 {
			break
		}
		absIdx := offset + idx
		lineNum := 1 + strings.Count(content[:absIdx], "\n")
		lineNums = append(lineNums, strconv.Itoa(lineNum))
		offset = absIdx + len(target)
		if len(lineNums) >= 8 || offset >= len(content) {
			break
		}
	}
	return strings.Join(lineNums, ", ")
}

func findClosestMatchPreview(oldLines, targetLines []string) string {
	if len(oldLines) == 0 {
		return "(file is empty)"
	}

	// Collect meaningful lines and identifier tokens from targetLines
	var anchors []string
	var identTokens []string
	seenTok := make(map[string]bool)
	for _, tl := range targetLines {
		tr := strings.TrimSpace(tl)
		if len(tr) >= 3 {
			anchors = append(anchors, tr)
		}
		for _, tok := range strings.FieldsFunc(tr, func(r rune) bool {
			return !((r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_')
		}) {
			if len(tok) >= 3 && !seenTok[tok] {
				seenTok[tok] = true
				identTokens = append(identTokens, tok)
			}
		}
	}

	bestLineIdx := 0
	bestScore := 0

	if len(anchors) > 0 || len(identTokens) > 0 {
		windowSize := len(targetLines)
		if windowSize < 3 {
			windowSize = 3
		}
		if windowSize > 30 {
			windowSize = 30
		}
		for i := 0; i < len(oldLines); i++ {
			score := 0
			end := i + windowSize
			if end > len(oldLines) {
				end = len(oldLines)
			}
			for k := i; k < end; k++ {
				olTrim := strings.TrimSpace(oldLines[k])
				if olTrim == "" {
					continue
				}
				for _, a := range anchors {
					if olTrim == a {
						score += 10
					} else if strings.Contains(olTrim, a) || strings.Contains(a, olTrim) {
						score += 4
					}
				}
				for _, tok := range identTokens {
					if strings.Contains(olTrim, tok) {
						score += 2
					}
				}
			}
			if score > bestScore {
				bestScore = score
				bestLineIdx = i
			}
		}
	}

	start := 0
	end := 25
	headerLabel := "File starts with:"
	if bestScore > 0 {
		start = bestLineIdx - 5
		if start < 0 {
			start = 0
		}
		end = bestLineIdx + len(targetLines) + 10
		headerLabel = fmt.Sprintf("Closest matching section in file (lines %d-%d):", start+1, min(end, len(oldLines)))
	}
	if end > len(oldLines) {
		end = len(oldLines)
	}

	var sb strings.Builder
	sb.WriteString(headerLabel + "\n")
	for i := start; i < end; i++ {
		sb.WriteString(fmt.Sprintf("%d: %s\n", i+1, oldLines[i]))
	}
	return strings.TrimRight(sb.String(), "\n")
}

func applySmartReplacement(oldContent, oldStr, newStr, relPath string) (string, error) {
	return applySmartReplacementWithOptions(oldContent, oldStr, newStr, relPath, false)
}

func hasDominantCRLF(s string) bool {
	crlf := strings.Count(s, "\r\n")
	if crlf == 0 {
		return false
	}
	lfOnly := strings.Count(s, "\n") - crlf
	return crlf > lfOnly
}

func applySmartReplacementWithOptions(oldContent, oldStr, newStr, relPath string, replaceAll bool) (string, error) {
	// Strategy 1: Exact substring match
	count := strings.Count(oldContent, oldStr)
	if count == 1 {
		return strings.Replace(oldContent, oldStr, newStr, 1), nil
	}
	if count > 1 {
		if replaceAll {
			return strings.ReplaceAll(oldContent, oldStr, newStr), nil
		}
		locs := findOccurrenceLineNumbers(oldContent, oldStr)
		return "", fmt.Errorf("Error: Target string found %d times in %s (at lines %s). Please provide a more specific target with surrounding context lines that matches exactly once, or set \"replace_all\": true.", count, relPath, locs)
	}

	// Strategy 2: Newline-normalized match (\r\n vs \n)
	normOld := normalizeNewlines(oldContent)
	normOldStr := normalizeNewlines(oldStr)
	normNewStr := normalizeNewlines(newStr)
	useCRLF := hasDominantCRLF(oldContent)

	countNorm := strings.Count(normOld, normOldStr)
	// Strategy 2.5: Strip accidental read_file line-number prefixes ONLY if raw newline-normalized match failed,
	// so legitimate YAML/JSON numeric keys like `1: "a"` are never stripped.
	if countNorm == 0 {
		if strippedOld, wasStripped := stripReadFileLinePrefixes(normOldStr); wasStripped && strings.TrimSpace(strippedOld) != "" {
			if strippedCount := strings.Count(normOld, strippedOld); strippedCount > 0 {
				normOldStr = strippedOld
				countNorm = strippedCount
				if strippedNew, newWasStripped := stripReadFileLinePrefixes(normNewStr); newWasStripped {
					normNewStr = strippedNew
				}
			}
		}
	}

	if countNorm == 1 {
		replaced := strings.Replace(normOld, normOldStr, normNewStr, 1)
		if useCRLF {
			return strings.ReplaceAll(replaced, "\n", "\r\n"), nil
		}
		return replaced, nil
	}
	if countNorm > 1 {
		if replaceAll {
			replaced := strings.ReplaceAll(normOld, normOldStr, normNewStr)
			if useCRLF {
				return strings.ReplaceAll(replaced, "\n", "\r\n"), nil
			}
			return replaced, nil
		}
		locs := findOccurrenceLineNumbers(normOld, normOldStr)
		return "", fmt.Errorf("Error: Target string found %d times in %s (newline-normalized, at lines %s). Please provide a more specific target or set \"replace_all\": true.", countNorm, relPath, locs)
	}

	// Strategy 3: Whitespace-tolerant line block match with relative indentation preservation
	targetLines := splitLines(normOldStr)
	var trimmedTarget []string
	for _, l := range targetLines {
		if strings.TrimSpace(l) != "" {
			trimmedTarget = append(trimmedTarget, strings.TrimSpace(l))
		}
	}

	oldLines := splitLines(normOld)
	var nonZeroIdx []int
	var nonZeroLines []string
	for idx, l := range oldLines {
		if strings.TrimSpace(l) != "" {
			nonZeroIdx = append(nonZeroIdx, idx)
			nonZeroLines = append(nonZeroLines, strings.TrimSpace(l))
		}
	}

	tLen := len(trimmedTarget)
	if tLen > 0 && len(nonZeroLines) >= tLen {
		var matches [][2]int
		for i := 0; i <= len(nonZeroLines)-tLen; i++ {
			match := true
			for j := 0; j < tLen; j++ {
				if nonZeroLines[i+j] != trimmedTarget[j] {
					match = false
					break
				}
			}
			if match {
				startOldIdx := nonZeroIdx[i]
				endOldIdx := nonZeroIdx[i+tLen-1] + 1
				matches = append(matches, [2]int{startOldIdx, endOldIdx})
			}
		}

		if len(matches) == 1 {
			startI := matches[0][0]
			endI := matches[0][1]
			repLines := shiftReplacementIndentation(splitLines(normNewStr), targetLines, oldLines[startI])

			var replacedLines []string
			replacedLines = append(replacedLines, oldLines[:startI]...)
			replacedLines = append(replacedLines, repLines...)
			replacedLines = append(replacedLines, oldLines[endI:]...)

			joined := strings.Join(replacedLines, "\n")
			if strings.HasSuffix(normOld, "\n") {
				joined += "\n"
			}
			if useCRLF {
				return strings.ReplaceAll(joined, "\n", "\r\n"), nil
			}
			return joined, nil
		}
		if len(matches) > 1 {
			if replaceAll {
				var replacedLines []string
				prevEnd := 0
				for _, m := range matches {
					if m[0] < prevEnd {
						continue
					}
					replacedLines = append(replacedLines, oldLines[prevEnd:m[0]]...)
					repLines := shiftReplacementIndentation(splitLines(normNewStr), targetLines, oldLines[m[0]])
					replacedLines = append(replacedLines, repLines...)
					prevEnd = m[1]
				}
				replacedLines = append(replacedLines, oldLines[prevEnd:]...)
				joined := strings.Join(replacedLines, "\n")
				if strings.HasSuffix(normOld, "\n") {
					joined += "\n"
				}
				if useCRLF {
					return strings.ReplaceAll(joined, "\n", "\r\n"), nil
				}
				return joined, nil
			}
			return "", fmt.Errorf("Error: Target string matched %d locations in %s with fuzzy matching. Please provide a more specific target with surrounding context lines.", len(matches), relPath)
		}
	}

	// Strategy 4: Closest-match failure preview with line numbers
	closestPreview := findClosestMatchPreview(oldLines, targetLines)
	return "", fmt.Errorf("Error: Target string not found in %s.\n%s", relPath, closestPreview)
}
