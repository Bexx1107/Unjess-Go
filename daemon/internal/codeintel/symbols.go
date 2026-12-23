package codeintel

import (
	"bufio"
	"bytes"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// SymbolNode represents an extracted code symbol (function, method, struct, etc.).
type SymbolNode struct {
	Name      string `json:"name"`
	Kind      string `json:"kind"` // "function", "method", "struct", "interface", "class", "const", "var"
	Signature string `json:"signature"`
	StartLine int    `json:"start_line"`
	EndLine   int    `json:"end_line"`
	Doc       string `json:"doc,omitempty"`
}

// -------------------------------------------------------------------------
// #3 & #8 AST Code Graph & AST-Native Refactoring
// -------------------------------------------------------------------------

// ExtractSymbols parses a source file and extracts its symbol declarations.
func ExtractSymbols(wsPath, relPath string) ([]SymbolNode, error) {
	absPath, err := resolveSafePath(wsPath, relPath)
	if err != nil {
		return nil, err
	}

	data, err := os.ReadFile(absPath)
	if err != nil {
		return nil, err
	}

	ext := strings.ToLower(filepath.Ext(relPath))
	if ext == ".go" {
		symbols, parseErr := extractGoSymbols(absPath, data)
		if parseErr == nil && len(symbols) > 0 {
			return symbols, nil
		}
		// If AST parse had an error (e.g. temporary syntax issue), fall back to structural parser
		return extractStructuralSymbols(data, ext)
	}

	return extractStructuralSymbols(data, ext)
}

// extractGoSymbols uses go/parser and go/ast for high-fidelity Go symbol extraction.
func extractGoSymbols(absPath string, data []byte) ([]SymbolNode, error) {
	fset := token.NewFileSet()
	node, err := parser.ParseFile(fset, absPath, data, parser.ParseComments)
	if err != nil {
		return nil, err
	}

	var symbols []SymbolNode
	lines := strings.Split(string(data), "\n")

	for _, decl := range node.Decls {
		switch d := decl.(type) {
		case *ast.FuncDecl:
			startLine := fset.Position(d.Pos()).Line
			endLine := fset.Position(d.End()).Line
			kind := "function"
			name := d.Name.Name

			if d.Recv != nil && len(d.Recv.List) > 0 {
				kind = "method"
				recvType := formatGoReceiver(d.Recv.List[0].Type)
				if recvType != "" {
					name = recvType + "." + d.Name.Name
				}
			}

			sig := getGoFunctionSignature(data, fset, d, lines, startLine)
			var doc string
			if d.Doc != nil {
				doc = strings.TrimSpace(d.Doc.Text())
			}

			symbols = append(symbols, SymbolNode{
				Name:      name,
				Kind:      kind,
				Signature: sig,
				StartLine: startLine,
				EndLine:   endLine,
				Doc:       doc,
			})

		case *ast.GenDecl:
			var genDoc string
			if d.Doc != nil {
				genDoc = strings.TrimSpace(d.Doc.Text())
			}

			for _, spec := range d.Specs {
				switch s := spec.(type) {
				case *ast.TypeSpec:
					startLine := fset.Position(s.Pos()).Line
					endLine := fset.Position(s.End()).Line
					kind := "type"
					switch s.Type.(type) {
					case *ast.StructType:
						kind = "struct"
					case *ast.InterfaceType:
						kind = "interface"
					}

					doc := genDoc
					if s.Doc != nil {
						doc = strings.TrimSpace(s.Doc.Text())
					}

					sig := getLineFromSlice(lines, startLine)
					symbols = append(symbols, SymbolNode{
						Name:      s.Name.Name,
						Kind:      kind,
						Signature: sig,
						StartLine: startLine,
						EndLine:   endLine,
						Doc:       doc,
					})

				case *ast.ValueSpec:
					kind := "var"
					if d.Tok == token.CONST {
						kind = "const"
					}
					startLine := fset.Position(s.Pos()).Line
					endLine := fset.Position(s.End()).Line
					doc := genDoc
					if s.Doc != nil {
						doc = strings.TrimSpace(s.Doc.Text())
					}

					for _, id := range s.Names {
						sig := getLineFromSlice(lines, startLine)
						symbols = append(symbols, SymbolNode{
							Name:      id.Name,
							Kind:      kind,
							Signature: sig,
							StartLine: startLine,
							EndLine:   endLine,
							Doc:       doc,
						})
					}
				}
			}
		}
	}

	return symbols, nil
}

func formatGoReceiver(expr ast.Expr) string {
	switch t := expr.(type) {
	case *ast.StarExpr:
		if id, ok := t.X.(*ast.Ident); ok {
			return "(*" + id.Name + ")"
		}
	case *ast.Ident:
		return "(" + t.Name + ")"
	}
	return ""
}

func getGoFunctionSignature(data []byte, fset *token.FileSet, d *ast.FuncDecl, lines []string, startLine int) string {
	if d.Body != nil {
		startOffset := fset.Position(d.Pos()).Offset
		bodyOffset := fset.Position(d.Body.Lbrace).Offset
		if startOffset >= 0 && bodyOffset <= len(data) && startOffset < bodyOffset {
			raw := string(data[startOffset:bodyOffset])
			raw = strings.TrimSpace(raw)
			raw = strings.Join(strings.Fields(raw), " ")
			return raw
		}
	}
	return getLineFromSlice(lines, startLine)
}

func getLineFromSlice(lines []string, lineNum int) string {
	if lineNum >= 1 && lineNum <= len(lines) {
		return strings.TrimSpace(lines[lineNum-1])
	}
	return ""
}

// extractStructuralSymbols handles Python indentation tracking and JS/TS/Rust/C brace tracking.
func extractStructuralSymbols(data []byte, ext string) ([]SymbolNode, error) {
	content := string(data)
	lines := strings.Split(content, "\n")

	if ext == ".py" {
		return extractPythonSymbols(lines)
	}

	return extractBraceSymbols(lines)
}

func countIndent(line string) int {
	indent := 0
	for _, r := range line {
		if r == ' ' {
			indent++
		} else if r == '\t' {
			indent += 4
		} else {
			break
		}
	}
	return indent
}

var (
	pyDefRegex   = regexp.MustCompile(`^[ \t]*(?:async\s+)?def\s+([a-zA-Z0-9_]+)\s*\(`)
	pyClassRegex = regexp.MustCompile(`^[ \t]*class\s+([a-zA-Z0-9_]+)`)
)

func extractPythonSymbols(lines []string) ([]SymbolNode, error) {
	var symbols []SymbolNode

	for i := 0; i < len(lines); i++ {
		line := lines[i]
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}

		var symName string
		var kind string

		if m := pyDefRegex.FindStringSubmatch(line); len(m) > 1 {
			symName = m[1]
			kind = "function"
			if countIndent(line) > 0 {
				kind = "method"
			}
		} else if m := pyClassRegex.FindStringSubmatch(line); len(m) > 1 {
			symName = m[1]
			kind = "class"
		}

		if symName == "" {
			continue
		}

		baseIndent := countIndent(line)
		startLine := i + 1
		sig := trimmed

		// Scan for end line based on indentation
		endLine := startLine
		lastNonEmpty := startLine

		for j := i + 1; j < len(lines); j++ {
			subTrim := strings.TrimSpace(lines[j])
			if subTrim == "" || strings.HasPrefix(subTrim, "#") {
				continue
			}
			if countIndent(lines[j]) <= baseIndent {
				// Block has finished
				break
			}
			lastNonEmpty = j + 1
		}
		endLine = lastNonEmpty

		// Extract docstring if present on immediately following lines
		var doc string
		if i+1 < len(lines) {
			nextTrim := strings.TrimSpace(lines[i+1])
			if strings.HasPrefix(nextTrim, `"""`) || strings.HasPrefix(nextTrim, `'''`) {
				quote := nextTrim[:3]
				var docLines []string
				rest := nextTrim[3:]
				if idx := strings.Index(rest, quote); idx >= 0 {
					doc = strings.TrimSpace(rest[:idx])
				} else {
					docLines = append(docLines, rest)
					for k := i + 2; k < len(lines) && k <= endLine; k++ {
						kLine := lines[k]
						if idx := strings.Index(kLine, quote); idx >= 0 {
							docLines = append(docLines, kLine[:idx])
							break
						}
						docLines = append(docLines, kLine)
					}
					doc = strings.TrimSpace(strings.Join(docLines, "\n"))
				}
			}
		}

		symbols = append(symbols, SymbolNode{
			Name:      symName,
			Kind:      kind,
			Signature: sig,
			StartLine: startLine,
			EndLine:   endLine,
			Doc:       doc,
		})
	}

	return symbols, nil
}

var (
	braceFuncRegex = regexp.MustCompile(`(?:^|[ \t]+)(?:export\s+)?(?:default\s+)?(?:async\s+)?function\s*\*?\s*([a-zA-Z0-9_$]+)`)
	braceClassReg  = regexp.MustCompile(`(?:^|[ \t]+)(?:export\s+)?class\s+([a-zA-Z0-9_$]+)`)
	braceInterReg  = regexp.MustCompile(`(?:^|[ \t]+)(?:export\s+)?interface\s+([a-zA-Z0-9_$]+)`)
	braceStructReg = regexp.MustCompile(`(?:^|[ \t]+)(?:pub(?:\([^)]*\))?\s+)?(?:struct|enum|trait)\s+([a-zA-Z0-9_]+)`)
	braceImplReg   = regexp.MustCompile(`(?:^|[ \t]+)impl(?:\s+<[^>]*>)?\s+([a-zA-Z0-9_]+)`)
	braceRustFn    = regexp.MustCompile(`(?:^|[ \t]+)(?:pub(?:\([^)]*\))?\s+)?(?:async\s+)?fn\s+([a-zA-Z0-9_]+)`)
	braceConstFn   = regexp.MustCompile(`(?:^|[ \t]+)(?:export\s+)?(?:const|let|var)\s+([a-zA-Z0-9_$]+)\s*=\s*(?:async\s*)?(?:\([^)]*\)|[a-zA-Z0-9_$]+)\s*=>`)
)

func extractBraceSymbols(lines []string) ([]SymbolNode, error) {
	var symbols []SymbolNode

	for i := 0; i < len(lines); i++ {
		line := lines[i]
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "//") || strings.HasPrefix(trimmed, "/*") {
			continue
		}

		var symName string
		var kind string

		if m := braceFuncRegex.FindStringSubmatch(line); len(m) > 1 {
			symName = m[1]
			kind = "function"
		} else if m := braceRustFn.FindStringSubmatch(line); len(m) > 1 {
			symName = m[1]
			kind = "function"
		} else if m := braceConstFn.FindStringSubmatch(line); len(m) > 1 {
			symName = m[1]
			kind = "function"
		} else if m := braceClassReg.FindStringSubmatch(line); len(m) > 1 {
			symName = m[1]
			kind = "class"
		} else if m := braceInterReg.FindStringSubmatch(line); len(m) > 1 {
			symName = m[1]
			kind = "interface"
		} else if m := braceStructReg.FindStringSubmatch(line); len(m) > 1 {
			symName = m[1]
			kind = "struct"
		} else if m := braceImplReg.FindStringSubmatch(line); len(m) > 1 {
			symName = m[1]
			kind = "struct"
		}

		if symName == "" {
			continue
		}

		startLine := i + 1
		sig := trimmed

		// Track braces to find end line
		braceCount := 0
		foundOpen := false
		endLine := startLine

		for j := i; j < len(lines); j++ {
			cleanLine := removeStringsAndComments(lines[j])
			for _, r := range cleanLine {
				if r == '{' {
					braceCount++
					foundOpen = true
				} else if r == '}' {
					braceCount--
				}
			}
			if foundOpen && braceCount <= 0 {
				endLine = j + 1
				break
			}
			if j == len(lines)-1 {
				endLine = len(lines)
			}
		}

		// Look for doc comments immediately preceding startLine
		var docLines []string
		for k := i - 1; k >= 0; k-- {
			pTrim := strings.TrimSpace(lines[k])
			if strings.HasPrefix(pTrim, "//") {
				docLines = append([]string{strings.TrimSpace(strings.TrimPrefix(pTrim, "//"))}, docLines...)
			} else if strings.HasPrefix(pTrim, "/*") || strings.HasPrefix(pTrim, "*") || strings.HasSuffix(pTrim, "*/") {
				cleaned := strings.Trim(pTrim, "/* ")
				docLines = append([]string{cleaned}, docLines...)
			} else {
				break
			}
		}
		doc := strings.Join(docLines, "\n")

		symbols = append(symbols, SymbolNode{
			Name:      symName,
			Kind:      kind,
			Signature: sig,
			StartLine: startLine,
			EndLine:   endLine,
			Doc:       doc,
		})
	}

	return symbols, nil
}

func removeStringsAndComments(line string) string {
	var sb strings.Builder
	inQuote := byte(0)
	runes := []byte(line)

	for i := 0; i < len(runes); i++ {
		b := runes[i]
		if inQuote != 0 {
			if b == inQuote && (i == 0 || runes[i-1] != '\\') {
				inQuote = 0
			}
			continue
		}
		if b == '"' || b == '\'' || b == '`' {
			inQuote = b
			continue
		}
		if b == '/' && i+1 < len(runes) && runes[i+1] == '/' {
			break
		}
		sb.WriteByte(b)
	}
	return sb.String()
}

// FormatFileOutline returns a readable AST outline of symbols in relPath.
func FormatFileOutline(wsPath, relPath string) (string, error) {
	symbols, err := ExtractSymbols(wsPath, relPath)
	if err != nil {
		return "", err
	}

	if len(symbols) == 0 {
		return fmt.Sprintf("File Outline: %s (no symbols found)", relPath), nil
	}

	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("File Outline: %s (%d symbols)\n", relPath, len(symbols)))
	for _, sym := range symbols {
		sb.WriteString(fmt.Sprintf("  - [%s] %s (lines %d-%d)\n", sym.Kind, sym.Name, sym.StartLine, sym.EndLine))
		if sym.Doc != "" {
			firstLine := strings.Split(sym.Doc, "\n")[0]
			sb.WriteString(fmt.Sprintf("      Doc: %s\n", firstLine))
		}
	}

	return strings.TrimRight(sb.String(), "\n"), nil
}

// isIgnoredDir returns true for common directories that should be skipped during repo walks.
func isIgnoredDir(name string) bool {
	switch name {
	case ".git", "node_modules", "target", "dist", ".unjess", "vendor", "build", "bin", "obj", ".idea", ".vscode", "__pycache__":
		return true
	default:
		return false
	}
}

// isCodeFile checks if a file extension represents code or text for indexing.
func isCodeFile(ext string) bool {
	switch ext {
	case ".go", ".py", ".ts", ".tsx", ".js", ".jsx", ".mjs", ".cjs", ".rs", ".c", ".cpp", ".h", ".hpp", ".html", ".css", ".json", ".yaml", ".yml", ".md", ".toml", ".sql":
		return true
	default:
		return false
	}
}

// FindSymbolCallers finds all definitions and call/reference sites of symbolName in wsPath.
func FindSymbolCallers(wsPath, symbolName string) (string, error) {
	if symbolName == "" {
		return "", fmt.Errorf("symbol name cannot be empty")
	}

	cleanWs, err := filepath.Abs(wsPath)
	if err != nil {
		return "", err
	}
	realWs, err := evalSymlinksWithFallback(cleanWs)
	if err != nil {
		return "", err
	}

	wordRegex, err := regexp.Compile(`\b` + regexp.QuoteMeta(symbolName) + `\b`)
	if err != nil {
		return "", err
	}

	type matchLocation struct {
		file string
		line int
		text string
	}

	var definitions []matchLocation
	var references []matchLocation

	err = filepath.Walk(realWs, func(path string, info os.FileInfo, walkErr error) error {
		if walkErr != nil {
			return nil
		}
		if info.IsDir() {
			if isIgnoredDir(info.Name()) {
				return filepath.SkipDir
			}
			return nil
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return nil
		}

		ext := strings.ToLower(filepath.Ext(path))
		if !isCodeFile(ext) {
			return nil
		}

		safePath, safeErr := resolveSafePath(realWs, path)
		if safeErr != nil {
			return nil
		}

		rel, err := filepath.Rel(realWs, safePath)
		if err != nil {
			return nil
		}
		rel = filepath.ToSlash(rel)

		data, err := os.ReadFile(safePath)
		if err != nil {
			return nil
		}

		if !wordRegex.Match(data) {
			return nil
		}

		// Extract symbols to distinguish definitions from calls
		symbols, _ := ExtractSymbols(realWs, rel)
		defLines := make(map[int]bool)
		for _, s := range symbols {
			if matchesSymbolName(s.Name, symbolName) {
				defLines[s.StartLine] = true
				definitions = append(definitions, matchLocation{
					file: rel,
					line: s.StartLine,
					text: s.Signature,
				})
			}
		}

		// Scan lines for references
		scanner := bufio.NewScanner(bytes.NewReader(data))
		lineNum := 0
		for scanner.Scan() {
			lineNum++
			lineText := scanner.Text()
			if wordRegex.MatchString(lineText) {
				if !defLines[lineNum] {
					references = append(references, matchLocation{
						file: rel,
						line: lineNum,
						text: strings.TrimSpace(lineText),
					})
				}
			}
		}

		return nil
	})

	if err != nil {
		return "", err
	}

	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("=== AST Code Graph & Callers Report for '%s' ===\n", symbolName))

	if len(definitions) == 0 && len(references) == 0 {
		sb.WriteString("No definitions or references found in workspace.\n")
		return sb.String(), nil
	}

	sb.WriteString(fmt.Sprintf("Definitions (%d found):\n", len(definitions)))
	for _, d := range definitions {
		sb.WriteString(fmt.Sprintf("  - %s:%d: %s\n", d.file, d.line, d.text))
	}

	sb.WriteString(fmt.Sprintf("References (%d found):\n", len(references)))
	for _, r := range references {
		sb.WriteString(fmt.Sprintf("  - %s:%d: %s\n", r.file, r.line, r.text))
	}

	return sb.String(), nil
}

// matchesSymbolName tests whether symName matches the target symbolName.
func matchesSymbolName(symName, target string) bool {
	if symName == target {
		return true
	}
	if strings.EqualFold(symName, target) {
		return true
	}
	// Receiver or dot notation: (*Server).handleChat or Server.handleChat
	if idx := strings.LastIndex(symName, "."); idx >= 0 {
		methodName := symName[idx+1:]
		if methodName == target || strings.EqualFold(methodName, target) {
			return true
		}
	}
	if strings.HasSuffix(strings.ToLower(symName), "."+strings.ToLower(target)) {
		return true
	}
	return false
}
