package codeintel

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// EditSymbol replaces the declaration of symbolName in relPath with newSymbolCode.
// It also attaches a callersReport of other files referencing this symbol.
func EditSymbol(wsPath, relPath, symbolName, newSymbolCode string) (oldContent string, updatedContent string, callersReport string, err error) {
	absPath, err := resolveSafePath(wsPath, relPath)
	if err != nil {
		return "", "", "", err
	}

	data, err := os.ReadFile(absPath)
	if err != nil {
		return "", "", "", err
	}
	oldContent = string(data)

	symbols, err := ExtractSymbols(wsPath, relPath)
	if err != nil {
		return "", "", "", err
	}

	var targetNode *SymbolNode
	for i := range symbols {
		if matchesSymbolName(symbols[i].Name, symbolName) {
			targetNode = &symbols[i]
			break
		}
	}

	if targetNode == nil {
		return "", "", "", fmt.Errorf("symbol %q not found in %s", symbolName, relPath)
	}

	isCRLF := strings.Contains(oldContent, "\r\n")
	lineSep := "\n"
	if isCRLF {
		lineSep = "\r\n"
	}

	// Normalize lines
	rawLines := strings.Split(strings.ReplaceAll(oldContent, "\r\n", "\n"), "\n")

	startIdx := targetNode.StartLine - 1
	endIdx := targetNode.EndLine // exclusive line index

	if startIdx < 0 || startIdx > len(rawLines) || endIdx < startIdx {
		return "", "", "", fmt.Errorf("invalid line coordinates for symbol %s [%d..%d]", symbolName, targetNode.StartLine, targetNode.EndLine)
	}
	if endIdx > len(rawLines) {
		endIdx = len(rawLines)
	}

	cleanNewCode := strings.TrimRight(strings.ReplaceAll(newSymbolCode, "\r\n", "\n"), "\n")

	var rebuilt []string
	rebuilt = append(rebuilt, rawLines[:startIdx]...)
	if cleanNewCode != "" {
		rebuilt = append(rebuilt, cleanNewCode)
	}
	rebuilt = append(rebuilt, rawLines[endIdx:]...)

	updatedContent = strings.Join(rebuilt, lineSep)

	if err := os.WriteFile(absPath, []byte(updatedContent), 0644); err != nil {
		return "", "", "", err
	}

	callersReport, _ = FindSymbolCallers(wsPath, symbolName)

	return oldContent, updatedContent, callersReport, nil
}

// RenameSymbolAcrossRepo performs word-boundary replacement of oldName with newName across code files.
func RenameSymbolAcrossRepo(wsPath, oldName, newName string) (modifiedFiles []string, totalReplacements int, err error) {
	if oldName == "" || newName == "" {
		return nil, 0, fmt.Errorf("oldName and newName cannot be empty")
	}

	cleanWs, err := filepath.Abs(wsPath)
	if err != nil {
		return nil, 0, err
	}

	wordRegex, err := regexp.Compile(`\b` + regexp.QuoteMeta(oldName) + `\b`)
	if err != nil {
		return nil, 0, err
	}

	err = filepath.Walk(cleanWs, func(path string, info os.FileInfo, walkErr error) error {
		if walkErr != nil {
			return nil
		}
		if info.IsDir() {
			if isIgnoredDir(info.Name()) {
				return filepath.SkipDir
			}
			return nil
		}

		ext := strings.ToLower(filepath.Ext(path))
		if !isCodeFile(ext) {
			return nil
		}

		data, err := os.ReadFile(path)
		if err != nil {
			return nil
		}

		matches := wordRegex.FindAllIndex(data, -1)
		if len(matches) == 0 {
			return nil
		}

		newData := wordRegex.ReplaceAll(data, []byte(newName))
		if err := os.WriteFile(path, newData, info.Mode().Perm()); err != nil {
			return err
		}

		rel, err := filepath.Rel(cleanWs, path)
		if err != nil {
			rel = path
		}
		modifiedFiles = append(modifiedFiles, filepath.ToSlash(rel))
		totalReplacements += len(matches)

		return nil
	})

	if err != nil {
		return nil, 0, err
	}

	return modifiedFiles, totalReplacements, nil
}
