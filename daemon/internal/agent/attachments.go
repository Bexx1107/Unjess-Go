package agent

import (
	"encoding/base64"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unjess-daemon/internal/llm"
	"unjess-daemon/internal/workspace"
)

func resolveMentions(wsPath, prompt string) string {
	enriched := prompt
	var contextSnippets []string

	// 1. @git status
	if strings.Contains(prompt, "@git status") {
		cmd := exec.Command("git", "status", "--short")
		cmd.Dir = wsPath
		if out, err := cmd.CombinedOutput(); err == nil {
			s := strings.TrimSpace(string(out))
			if s != "" {
				contextSnippets = append(contextSnippets, fmt.Sprintf("<referenced_context type=\"git_status\">\n%s\n</referenced_context>", s))
			}
		}
	}

	// 2. @git diff
	if strings.Contains(prompt, "@git diff") {
		cmd := exec.Command("git", "diff", "HEAD")
		cmd.Dir = wsPath
		if out, err := cmd.CombinedOutput(); err == nil {
			s := strings.TrimSpace(string(out))
			if s != "" {
				if len(s) > 40000 {
					s = s[:40000] + "\n... [truncated]"
				}
				contextSnippets = append(contextSnippets, fmt.Sprintf("<referenced_context type=\"git_diff\">\n%s\n</referenced_context>", s))
			}
		}
	}

	// 3. @file mentions: @filename.ext or @path/to/filename.ext or @file:path
	fileRegex := regexp.MustCompile(`@(?:file:)?([a-zA-Z0-9_\-\./\\]+\.[a-zA-Z0-9]+)`)
	matches := fileRegex.FindAllStringSubmatch(prompt, -1)
	seen := make(map[string]bool)
	for _, m := range matches {
		if len(m) < 2 {
			continue
		}
		target := m[1]
		if strings.HasPrefix(target, "git") {
			continue
		}
		if seen[target] {
			continue
		}
		seen[target] = true

		safePath, err := workspace.ResolveSafePath(wsPath, target)
		if err != nil {
			continue
		}
		info, err := os.Stat(safePath)
		if err != nil || info.IsDir() {
			continue
		}
		if info.Size() > 60000 {
			contextSnippets = append(contextSnippets, fmt.Sprintf("<referenced_context file=\"%s\">\n[File too large (%d bytes). Use read_file or grep_search.]\n</referenced_context>", target, info.Size()))
			continue
		}
		data, err := os.ReadFile(safePath)
		if err != nil {
			continue
		}
		contextSnippets = append(contextSnippets, fmt.Sprintf("<referenced_context file=\"%s\">\n%s\n</referenced_context>", target, string(data)))
	}

	if len(contextSnippets) > 0 {
		enriched += "\n\n" + strings.Join(contextSnippets, "\n\n")
	}
	return enriched
}

func processAttachments(wsPath string, attachments []map[string]any) (string, []map[string]any) {
	if len(attachments) == 0 {
		return "", nil
	}

	attDir := filepath.Join(wsPath, ".unjess_attachments")
	_ = os.MkdirAll(attDir, 0755)

	var extraPrompt strings.Builder
	var summaries []map[string]any

	for _, att := range attachments {
		rawName := fmt.Sprint(att["name"])
		if rawName == "" || rawName == "<nil>" {
			rawName = "attachment.txt"
		}
		cleanName := filepath.Base(rawName)
		savedPath := filepath.Join(attDir, cleanName)

		rawB64 := fmt.Sprint(att["data_base64"])
		if rawB64 == "<nil>" {
			rawB64 = ""
		}
		rawText := fmt.Sprint(att["text_content"])
		if rawText == "<nil>" {
			rawText = ""
		}

		var extractedText string
		if rawB64 != "" {
			if idx := strings.Index(rawB64, ","); idx != -1 {
				rawB64 = rawB64[idx+1:]
			}
			data, err := base64.StdEncoding.DecodeString(rawB64)
			if err == nil {
				_ = os.WriteFile(savedPath, data, 0644)
				if isTextData(data) {
					extractedText = string(data)
				} else {
					extractedText = fmt.Sprintf("[Binary attachment saved at .unjess_attachments/%s (%d bytes)]", cleanName, len(data))
				}
			}
		} else if rawText != "" {
			_ = os.WriteFile(savedPath, []byte(rawText), 0644)
			extractedText = rawText
		}

		if len(extractedText) > 60000 {
			extractedText = extractedText[:60000] + "\n... [truncated]"
		}

		extraPrompt.WriteString(fmt.Sprintf("\n\n<attached_file name=\"%s\" saved_path=\".unjess_attachments/%s\">\n%s\n</attached_file>", cleanName, cleanName, extractedText))

		fi, _ := os.Stat(savedPath)
		var size int64
		if fi != nil {
			size = fi.Size()
		}
		summaries = append(summaries, map[string]any{
			"name":      cleanName,
			"size":      size,
			"mime_type": fmt.Sprint(att["mime_type"]),
		})
	}

	return extraPrompt.String(), summaries
}

func processImages(wsPath string, images []map[string]any) (string, []llm.ImageAttachment, []map[string]any) {
	if len(images) == 0 {
		return "", nil, nil
	}
	var attDir string
	if strings.TrimSpace(wsPath) != "" {
		attDir = filepath.Join(wsPath, ".unjess_attachments")
		_ = os.MkdirAll(attDir, 0755)
	}

	var extraPrompt strings.Builder
	var llmImages []llm.ImageAttachment
	var previewImages []map[string]any
	stamp := time.Now().Format("20060102_150405")

	for i, img := range images {
		rawName := fmt.Sprint(img["name"])
		if rawName == "" || rawName == "<nil>" {
			rawName = "image.png"
		}
		cleanName := filepath.Base(rawName)
		mimeType := fmt.Sprint(img["mime_type"])
		if mimeType == "" || mimeType == "<nil>" {
			mimeType = "image/png"
		}
		rawData := fmt.Sprint(img["data"])
		if rawData == "<nil>" {
			rawData = ""
		}

		cleanData := rawData
		if idx := strings.Index(cleanData, ","); idx != -1 && strings.HasPrefix(cleanData, "data:") {
			cleanData = cleanData[idx+1:]
		}

		savedRelPath := ""
		savedBytes := 0
		if attDir != "" && cleanData != "" {
			if decoded, err := base64.StdEncoding.DecodeString(cleanData); err == nil && len(decoded) > 0 {
				ext := strings.ToLower(filepath.Ext(cleanName))
				if ext == "" {
					switch strings.ToLower(mimeType) {
					case "image/jpeg", "image/jpg":
						ext = ".jpg"
					case "image/webp":
						ext = ".webp"
					case "image/gif":
						ext = ".gif"
					default:
						ext = ".png"
					}
					cleanName = cleanName + ext
				}
				base := strings.TrimSuffix(cleanName, filepath.Ext(cleanName))
				finalName := cleanName
				lowBase := strings.ToLower(base)
				// Avoid overwriting generic clipboard paste names (e.g. image.png) across pastes.
				isGeneric := lowBase == "image" || lowBase == "pasted-image" || lowBase == "clipboard" || lowBase == "screenshot"
				if isGeneric {
					finalName = fmt.Sprintf("%s_%s_%d%s", base, stamp, i+1, ext)
				}
				savedPath := filepath.Join(attDir, finalName)
				if _, statErr := os.Stat(savedPath); statErr == nil {
					finalName = fmt.Sprintf("%s_%s_%d%s", base, stamp, i+1, ext)
					savedPath = filepath.Join(attDir, finalName)
				}
				if writeErr := os.WriteFile(savedPath, decoded, 0644); writeErr == nil {
					savedRelPath = ".unjess_attachments/" + finalName
					savedBytes = len(decoded)
					cleanName = finalName
					extraPrompt.WriteString(fmt.Sprintf(
						"\n\n<attached_image name=\"%s\" saved_path=\"%s\" mime_type=\"%s\" bytes=\"%d\">The user attached/pasted this image. Its exact original bytes are saved on disk at %s — use that path directly if you need to inspect, copy, edit, or reference the file.</attached_image>",
						finalName, savedRelPath, mimeType, savedBytes, savedRelPath,
					))
				}
			}
		}

		llmImages = append(llmImages, llm.ImageAttachment{
			Name:     cleanName,
			MimeType: mimeType,
			Data:     cleanData,
		})

		dataURL := rawData
		if !strings.HasPrefix(dataURL, "data:") {
			dataURL = fmt.Sprintf("data:%s;base64,%s", mimeType, cleanData)
		}
		prev := map[string]any{
			"name":      cleanName,
			"mime_type": mimeType,
			"data_url":  dataURL,
		}
		if savedRelPath != "" {
			prev["saved_path"] = savedRelPath
			prev["size"] = savedBytes
		}
		previewImages = append(previewImages, prev)
	}
	return extraPrompt.String(), llmImages, previewImages
}
