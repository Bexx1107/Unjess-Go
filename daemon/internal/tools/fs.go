package tools

import (
	"bufio"
	"context"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
	"unjess-daemon/internal/codeintel"
	"unjess-daemon/internal/frontier"
)

func (t *ToolExecutor) executeReadFile(args map[string]any) (string, bool) {
	relPath := getString(args, "path", "file_path", "target_file", "file")
	if strings.TrimSpace(relPath) == "" {
		return "Error: path is required", false
	}

	safePath, err := t.resolveReadPath(relPath)
	if err != nil {
		return fmt.Sprintf("Error: %v", err), false
	}

	info, err := os.Stat(safePath)
	if err != nil {
		if os.IsNotExist(err) {
			t.MarkFileAbsent(safePath)
			t.MarkFileAbsent(relPath)
		}
		return fmt.Sprintf("Error: file not found: %s", relPath), false
	}
	if info.IsDir() {
		return t.executeListDir(map[string]any{"path": relPath})
	}

	// If the requested file is an image (.png, .jpg, .jpeg, .webp, .gif, .bmp), load & attach it to Vision input instead of reading binary bytes as text!
	if frontier.IsSupportedImageExtension(safePath) {
		dataURI, mimeType, imgW, imgH, origSz, optSz, loadErr := frontier.LoadAndOptimizeImageForVision(safePath, 1568)
		if loadErr != nil {
			return fmt.Sprintf("Error loading image %s: %v", relPath, loadErr), false
		}
		t.QueueVisionImage(filepath.Base(safePath), dataURI)
		dimInfo := ""
		if imgW > 0 && imgH > 0 {
			dimInfo = fmt.Sprintf(", %dx%d px", imgW, imgH)
		}
		return fmt.Sprintf("Image file loaded and attached to your Vision input (%s%s, %d KB -> %d KB optimized): %s — you can now see and inspect this image directly.",
			mimeType, dimInfo, origSz/1024, optSz/1024, filepath.ToSlash(relPath)), true
	}

	startLine := getInt(args, "start_line", "startLine", "StartLine", "offset", "from_line", "from")
	endLine := getInt(args, "end_line", "endLine", "EndLine", "limit", "to_line", "to")

	// If file is large (>1MB), stream line by line with bufio.Reader to avoid large allocations
	if info.Size() > 1024*1024 {
		file, err := os.Open(safePath)
		if err != nil {
			return fmt.Sprintf("Error reading file: %v", err), false
		}
		defer file.Close()

		reader := bufio.NewReader(file)
		lineNum := 0
		var sb strings.Builder

		s := 0
		if startLine > 0 {
			s = startLine - 1
		}
		e := -1
		if endLine > 0 {
			e = endLine
		}
		const maxLines = 1000
		const maxReadBytes = 120000
		if e <= 0 || (e-s) > maxLines {
			e = s + maxLines
		}

		byteCapped := false
		lastShownLine := s
		for {
			lineStr, err := reader.ReadString('\n')
			if len(lineStr) > 0 {
				lineNum++
				if !byteCapped && lineNum >= (s+1) && lineNum <= e {
					cleanLine := strings.TrimRight(lineStr, "\r\n")
					if runeLen := utf8.RuneCountInString(cleanLine); runeLen > 4000 {
						cleanLine = truncateRunesHead(cleanLine, 4000) + fmt.Sprintf(" ... [line truncated: %d chars total]", runeLen)
					}
					entry := fmt.Sprintf("%d: %s\n", lineNum, cleanLine)
					if sb.Len()+len(entry) > maxReadBytes {
						byteCapped = true
					} else {
						sb.WriteString(entry)
						lastShownLine = lineNum
					}
				}
			}
			if err != nil {
				break
			}
		}
		total := lineNum
		if s >= total && total > 0 {
			return fmt.Sprintf("Error: start_line %d exceeds file length (%d lines)", startLine, total), false
		}
		if e > total {
			e = total
		}
		if byteCapped && lastShownLine >= s+1 {
			e = lastShownLine
		}
		t.MarkFileRead(safePath)
		t.MarkFileRead(relPath)
		header := fmt.Sprintf("File: %s (%d lines total, showing %d-%d)\n", filepath.ToSlash(relPath), total, s+1, e)
		out := header + strings.TrimRight(sb.String(), "\n")
		if byteCapped {
			out += fmt.Sprintf("\n... [Truncated at %d KB output budget (stopped at line %d of %d). Use start_line/end_line or grep_search to inspect further.]", maxReadBytes/1000, e, total)
		}
		return out, true
	}

	data, err := os.ReadFile(safePath)
	if err != nil {
		return fmt.Sprintf("Error reading file: %v", err), false
	}

	t.MarkFileRead(safePath)
	t.MarkFileRead(relPath)

	content := string(data)
	lines := splitLines(content)
	total := len(lines)

	s := 0
	if startLine > 0 {
		s = startLine - 1
	}
	e := total
	if endLine > 0 && endLine <= total {
		e = endLine
	}

	if s >= total && total > 0 {
		return fmt.Sprintf("Error: start_line %d exceeds file length (%d lines)", startLine, total), false
	}

	const maxLines = 1000
	const maxReadBytes = 120000
	if (e - s) > maxLines {
		e = s + maxLines
	}

	var body strings.Builder
	byteCapped := false
	lastShownLine := s
	for i := s; i < e; i++ {
		line := lines[i]
		if runeLen := utf8.RuneCountInString(line); runeLen > 4000 {
			line = truncateRunesHead(line, 4000) + fmt.Sprintf(" ... [line truncated: %d chars total]", runeLen)
		}
		entry := fmt.Sprintf("%d: %s\n", i+1, line)
		if body.Len()+len(entry) > maxReadBytes {
			byteCapped = true
			break
		}
		body.WriteString(entry)
		lastShownLine = i + 1
	}
	if byteCapped && lastShownLine >= s+1 {
		e = lastShownLine
	}

	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("File: %s (%d lines total, showing %d-%d)\n", filepath.ToSlash(relPath), total, s+1, e))
	sb.WriteString(strings.TrimRight(body.String(), "\n"))
	if byteCapped {
		sb.WriteString(fmt.Sprintf("\n... [Truncated at %d KB output budget (stopped at line %d of %d). Use start_line/end_line or grep_search to inspect further.]", maxReadBytes/1000, e, total))
	}

	return sb.String(), true
}

// writeFileAtomic writes data via a temporary file in the same directory, calls Sync(),
// preserves existing file permissions when overwriting, and atomically renames into place.
func writeFileAtomic(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	mode := perm
	if info, statErr := os.Stat(path); statErr == nil && !info.IsDir() {
		mode = info.Mode().Perm()
	}
	tmp, err := os.CreateTemp(dir, ".unjess-tmp-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	_ = os.Chmod(tmpPath, mode)
	if err := os.Rename(tmpPath, path); err != nil {
		return err
	}
	cleanup = false
	return nil
}

// writeFileWithRetry atomically writes data to a file, retrying up to 3 times on Windows in case of transient file locks.
func writeFileWithRetry(path string, data []byte, perm os.FileMode) error {
	var err error
	for attempt := 0; attempt < 4; attempt++ {
		err = writeFileAtomic(path, data, perm)
		if err == nil {
			return nil
		}
		if runtime.GOOS == "windows" && attempt < 3 {
			time.Sleep(120 * time.Millisecond)
			continue
		}
		break
	}
	return err
}

func (t *ToolExecutor) executeWriteFile(ctx context.Context, args map[string]any) (string, bool) {
	relPath := getString(args, "path", "file_path", "target_file", "file")
	if strings.TrimSpace(relPath) == "" {
		return "Error: path is required", false
	}
	content := getString(args, "content", "code")

	safePath, err := t.resolveWriteTargetPath(relPath)
	if err != nil {
		return fmt.Sprintf("Error: %v", err), false
	}

	rel, err := filepath.Rel(t.WorkspacePath, safePath)
	if err != nil || strings.HasPrefix(rel, "..") {
		rel = safePath
	}
	relSlash := filepath.ToSlash(rel)

	if t.IsProtected(relPath) || t.IsProtected(safePath) || t.IsProtected(relSlash) {
		return fmt.Sprintf("PermissionDenied: '%s' is locked by task specification. Modifying or overwriting this file is strictly forbidden.", relSlash), false
	}

	var oldContent string
	existed := false
	action := "created"
	if existingBytes, err := os.ReadFile(safePath); err == nil {
		if t.EnforceReadBeforeEdit {
			if freshErr := t.CheckFileFreshness(safePath, relSlash, existingBytes); freshErr != nil {
				return freshErr.Error(), false
			}
		}
		oldContent = string(existingBytes)
		existed = true
		action = "modified"
	}

	// Record snapshot before modifying file
	t.mu.Lock()
	t.recordSnapshotLocked(relSlash, existed, oldContent)
	t.mu.Unlock()

	if err := os.MkdirAll(filepath.Dir(safePath), 0755); err != nil {
		return fmt.Sprintf("Error creating directories: %v", err), false
	}

	if err := writeFileWithRetry(safePath, []byte(content), 0644); err != nil {
		return fmt.Sprintf("Error writing file: %v", err), false
	}

	diffStr, adds, dels := ComputeUnifiedDiff(relSlash, oldContent, content)

	t.mu.Lock()
	t.touchFile(relSlash, action, false)
	t.recordDiff(relSlash, action, diffStr, adds, dels)
	t.mu.Unlock()
	t.MarkFileRead(safePath)
	t.MarkFileRead(relSlash)

	linesCount := len(splitLines(content))
	res := fmt.Sprintf("Successfully wrote %d lines to %s", linesCount, relSlash)
	lintFeedback := codeintel.RunPostEditCheck(ctx, t.WorkspacePath, relPath)
	if lintFeedback != "" {
		res += "\n" + lintFeedback
	}
	return res, true
}

type editHunkSpec struct {
	oldStr     string
	newStr     string
	replaceAll bool
}

func extractEditHunks(args map[string]any) ([]editHunkSpec, error) {
	if rawEdits, hasEdits := args["edits"]; hasEdits && rawEdits != nil {
		var items []map[string]any
		switch typed := rawEdits.(type) {
		case []any:
			for _, item := range typed {
				if m, ok := item.(map[string]any); ok {
					items = append(items, m)
				}
			}
		case []map[string]any:
			items = append(items, typed...)
		}
		if len(items) > 0 {
			hunks := make([]editHunkSpec, 0, len(items))
			for idx, m := range items {
				oldS := getString(m, "old_string", "old_str", "oldText", "old_text", "target", "old_content", "search", "find")
				newS := getString(m, "new_string", "new_str", "newText", "new_text", "replacement", "new_content", "replace")
				if oldS == "" {
					return nil, fmt.Errorf("Error: edits[%d].old_string is required", idx)
				}
				repAll := getBool(m, "replace_all", "replaceAll")
				hunks = append(hunks, editHunkSpec{
					oldStr:     oldS,
					newStr:     newS,
					replaceAll: repAll,
				})
			}
			return hunks, nil
		}
	}
	oldStr := getString(args, "old_string", "target", "old_content")
	newStr := getString(args, "new_string", "replacement", "new_content")
	if oldStr == "" {
		return nil, fmt.Errorf("Error: old_string is required")
	}
	replaceAll := getBool(args, "replace_all", "replaceAll")
	return []editHunkSpec{
		{
			oldStr:     oldStr,
			newStr:     newStr,
			replaceAll: replaceAll,
		},
	}, nil
}

func (t *ToolExecutor) executeEditFile(ctx context.Context, args map[string]any) (string, bool) {
	relPath := getString(args, "path", "file_path", "target_file", "file")
	if strings.TrimSpace(relPath) == "" {
		return "Error: path is required", false
	}
	hunks, hunkErr := extractEditHunks(args)
	if hunkErr != nil {
		return hunkErr.Error(), false
	}

	safePath, err := t.resolveWriteTargetPath(relPath)
	if err != nil {
		return fmt.Sprintf("Error: %v", err), false
	}

	rel, err := filepath.Rel(t.WorkspacePath, safePath)
	if err != nil || strings.HasPrefix(rel, "..") {
		rel = safePath
	}
	relSlash := filepath.ToSlash(rel)

	if t.IsProtected(relPath) || t.IsProtected(safePath) || t.IsProtected(relSlash) {
		return fmt.Sprintf("PermissionDenied: '%s' is locked by task specification. Modifying or overwriting this file is strictly forbidden.", relSlash), false
	}

	if t.EnforceReadBeforeEdit && !t.HasReadFile(safePath) && !t.HasReadFile(relSlash) && !t.HasReadFile(relPath) {
		return fmt.Sprintf("Error: File '%s' has not been read yet in this session. Read it first with read_file before editing it so you have exact line contents and indentation.", relSlash), false
	}

	data, err := os.ReadFile(safePath)
	if err != nil {
		return fmt.Sprintf("Error reading file: %v", err), false
	}
	if t.EnforceReadBeforeEdit {
		if freshErr := t.CheckFileFreshness(safePath, relSlash, data); freshErr != nil {
			return freshErr.Error(), false
		}
	}
	oldContent := string(data)

	// In-memory preflight simulation across all hunks (atomic rollback if any hunk fails)
	simContent := oldContent
	for idx, h := range hunks {
		nextContent, applyErr := applySmartReplacementWithOptions(simContent, h.oldStr, h.newStr, relSlash, h.replaceAll)
		if applyErr != nil {
			if len(hunks) > 1 {
				return fmt.Sprintf("Error in edit hunk %d/%d (preflight aborted, 0 bytes modified on disk): %v", idx+1, len(hunks), applyErr), false
			}
			return applyErr.Error(), false
		}
		simContent = nextContent
	}
	newContent := simContent

	// Record snapshot before modifying file
	t.mu.Lock()
	t.recordSnapshotLocked(relSlash, true, oldContent)
	t.mu.Unlock()

	if err := writeFileWithRetry(safePath, []byte(newContent), 0644); err != nil {
		return fmt.Sprintf("Error writing modified file: %v", err), false
	}

	diffStr, adds, dels := ComputeUnifiedDiff(relSlash, oldContent, newContent)

	t.mu.Lock()
	t.touchFile(relSlash, "modified", false)
	t.recordDiff(relSlash, "modified", diffStr, adds, dels)
	t.mu.Unlock()
	t.MarkFileRead(safePath)
	t.MarkFileRead(relSlash)

	res := fmt.Sprintf("Successfully edited %s\n\n%s", relSlash, diffStr)
	lintFeedback := codeintel.RunPostEditCheck(ctx, t.WorkspacePath, relPath)
	if lintFeedback != "" {
		res += "\n" + lintFeedback
	}
	return res, true
}

func (t *ToolExecutor) executeListDir(args map[string]any) (string, bool) {
	p := getString(args, "path")
	if strings.TrimSpace(p) == "" {
		p = "."
	}

	safePath, err := t.resolveReadPath(p)
	if err != nil {
		return fmt.Sprintf("Error: %v", err), false
	}

	entries, err := os.ReadDir(safePath)
	if err != nil {
		return fmt.Sprintf("Error reading directory: %v", err), false
	}

	var dirs []os.DirEntry
	var files []os.DirEntry

	for _, entry := range entries {
		name := entry.Name()
		if strings.HasPrefix(name, ".") && name != ".gitignore" && name != ".env.example" {
			continue
		}
		if entry.IsDir() {
			if isIgnoredDirName(name) {
				continue
			}
			dirs = append(dirs, entry)
		} else {
			files = append(files, entry)
		}
	}

	sort.Slice(dirs, func(i, j int) bool {
		return strings.ToLower(dirs[i].Name()) < strings.ToLower(dirs[j].Name())
	})
	sort.Slice(files, func(i, j int) bool {
		return strings.ToLower(files[i].Name()) < strings.ToLower(files[j].Name())
	})

	var sb strings.Builder
	totalItems := len(dirs) + len(files)
	cleanRel := filepath.ToSlash(p)
	if cleanRel == "" {
		cleanRel = "."
	}
	sb.WriteString(fmt.Sprintf("Directory: %s (%d items)\n", cleanRel, totalItems))

	for _, d := range dirs {
		sb.WriteString(fmt.Sprintf("  [DIR] %s/\n", d.Name()))
	}
	for _, f := range files {
		var sz int64
		if info, err := f.Info(); err == nil {
			sz = info.Size()
		}
		sb.WriteString(fmt.Sprintf("  [FILE] %s (%s)\n", f.Name(), formatSize(sz)))
	}

	if totalItems == 0 {
		sb.WriteString("  (empty directory)\n")
	}

	return strings.TrimRight(sb.String(), "\n"), true
}

func (t *ToolExecutor) executeGrepSearch(ctx context.Context, args map[string]any) (string, bool) {
	pattern := getString(args, "pattern", "query")
	if strings.TrimSpace(pattern) == "" {
		return "Error: pattern is required", false
	}

	targetRel := getString(args, "path")
	if strings.TrimSpace(targetRel) == "" {
		targetRel = "."
	}

	safePath, err := t.resolveReadPath(targetRel)
	if err != nil {
		return fmt.Sprintf("Error: %v", err), false
	}

	// Try ripgrep if available (pass "--" before pattern to prevent flag injection like --pre=...)
	if rgPath, err := exec.LookPath("rg"); err == nil {
		cmd := exec.CommandContext(ctx, rgPath, "--line-number", "--no-heading", "--color=never", "--max-count=50", "--no-follow", "--", pattern, safePath)
		cmd.Dir = t.WorkspacePath
		setHideWindow(cmd)
		out, runErr := cmd.Output()
		if runErr == nil {
			res := strings.TrimSpace(string(out))
			if res != "" {
				lines := strings.Split(res, "\n")
				return fmt.Sprintf("Found %d match(es) for '%s':\n\n%s", len(lines), pattern, res), true
			}
			return fmt.Sprintf("No matches found for: %s", pattern), true
		}
		if exitErr, ok := runErr.(*exec.ExitError); ok && exitErr.ExitCode() == 1 {
			return fmt.Sprintf("No matches found for: %s", pattern), true
		}
	}

	// Pure Go fallback grep search
	var re *regexp.Regexp
	re, err = regexp.Compile("(?i)" + regexp.QuoteMeta(pattern))
	if err != nil {
		return fmt.Sprintf("Error compiling search pattern: %v", err), false
	}

	var results []string
	const maxMatches = 50

	_ = filepath.WalkDir(safePath, func(curPath string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil || len(results) >= maxMatches {
			return nil
		}
		name := d.Name()
		if d.IsDir() {
			if isIgnoredDirName(name) || (strings.HasPrefix(name, ".") && name != ".github") {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasPrefix(name, ".") && name != ".gitignore" {
			return nil
		}
		if isBinaryOrHeavyFile(name) {
			return nil
		}

		info, err := d.Info()
		if err != nil || info.Size() > 2*1024*1024 { // Skip files > 2MB
			return nil
		}

		data, err := os.ReadFile(curPath)
		if err != nil {
			return nil
		}

		rel, _ := filepath.Rel(t.WorkspacePath, curPath)
		relSlash := filepath.ToSlash(rel)
		lines := splitLines(string(data))

		for idx, line := range lines {
			if re.MatchString(line) {
				results = append(results, fmt.Sprintf("%s:%d: %s", relSlash, idx+1, strings.TrimRight(line, "\r")))
				if len(results) >= maxMatches {
					break
				}
			}
		}

		return nil
	})

	if len(results) == 0 {
		return fmt.Sprintf("No matches found for: %s", pattern), true
	}

	header := fmt.Sprintf("Found %d match(es) for '%s'", len(results), pattern)
	if len(results) >= maxMatches {
		header += fmt.Sprintf(" (capped at %d)", maxMatches)
	}
	return header + ":\n\n" + strings.Join(results, "\n"), true
}

func (t *ToolExecutor) executeFindByName(args map[string]any) (string, bool) {
	pattern := getString(args, "pattern")
	if strings.TrimSpace(pattern) == "" {
		return "Error: pattern is required", false
	}

	searchRoot := t.WorkspacePath
	if pathArg := getString(args, "path", "dir", "directory"); strings.TrimSpace(pathArg) != "" {
		resolved, err := t.resolveReadPath(pathArg)
		if err != nil {
			return fmt.Sprintf("Error: %v", err), false
		}
		searchRoot = resolved
	}

	patLower := strings.ToLower(pattern)
	var matches []string
	const maxMatches = 100

	_ = filepath.WalkDir(searchRoot, func(curPath string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil || len(matches) >= maxMatches {
			return nil
		}
		name := d.Name()
		if d.IsDir() {
			if isIgnoredDirName(name) || (strings.HasPrefix(name, ".") && name != ".github") {
				return filepath.SkipDir
			}
			return nil
		}

		matched, err := filepath.Match(patLower, strings.ToLower(name))
		if err == nil && matched {
			rel, err := filepath.Rel(searchRoot, curPath)
			if err == nil {
				matches = append(matches, filepath.ToSlash(rel))
			}
		}
		return nil
	})

	if len(matches) == 0 {
		return fmt.Sprintf("No files matching '%s' found.", pattern), true
	}

	sort.Strings(matches)
	return fmt.Sprintf("Found %d file(s):\n%s", len(matches), strings.Join(matches, "\n")), true
}
