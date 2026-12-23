package tools

import (
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"
)

func hashBytesFNV1a(data []byte) uint64 {
	var h uint64 = 14695981039346656037
	for _, b := range data {
		h ^= uint64(b)
		h *= 1099511628211
	}
	if h == 0 {
		return 1
	}
	return h
}

func truncateRunesHead(s string, maxRunes int) string {
	if maxRunes <= 0 {
		return ""
	}
	if utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	r := []rune(s)
	return string(r[:maxRunes])
}

func truncateRunesTail(s string, maxRunes int) string {
	if maxRunes <= 0 {
		return ""
	}
	if utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	r := []rune(s)
	return string(r[len(r)-maxRunes:])
}

func truncatePreview(s string, max int) string {
	if max <= 0 {
		return ""
	}
	if utf8.RuneCountInString(s) <= max {
		return s
	}
	return truncateRunesHead(s, max) + "..."
}

func normalizeNewlines(s string) string {
	s = strings.ReplaceAll(s, "\r\r\n", "\n")
	s = strings.ReplaceAll(s, "\r\n", "\n")
	return strings.ReplaceAll(s, "\r", "\n")
}

func splitLines(s string) []string {
	if len(s) == 0 {
		return nil
	}
	norm := normalizeNewlines(s)
	if strings.HasSuffix(norm, "\n") {
		norm = norm[:len(norm)-1]
	}
	if len(norm) == 0 {
		return []string{""}
	}
	return strings.Split(norm, "\n")
}

func getString(args map[string]any, keys ...string) string {
	for _, k := range keys {
		if val, ok := args[k]; ok && val != nil {
			if s, ok := val.(string); ok {
				return s
			}
			return fmt.Sprintf("%v", val)
		}
	}
	return ""
}

func getInt(args map[string]any, keys ...string) int {
	for _, key := range keys {
		if val, ok := args[key]; ok && val != nil {
			switch v := val.(type) {
			case int:
				return v
			case int64:
				return int(v)
			case float64:
				return int(v)
			case float32:
				return int(v)
			case string:
				if n, err := strconv.Atoi(strings.TrimSpace(v)); err == nil {
					return n
				}
			}
		}
	}
	return 0
}

func formatSize(sizeBytes int64) string {
	if sizeBytes < 1024 {
		return fmt.Sprintf("%d B", sizeBytes)
	}
	if sizeBytes < 1024*1024 {
		return fmt.Sprintf("%.1f KB", float64(sizeBytes)/1024.0)
	}
	return fmt.Sprintf("%.1f MB", float64(sizeBytes)/(1024.0*1024.0))
}

func getBool(args map[string]any, keys ...string) bool {
	for _, key := range keys {
		if val, ok := args[key]; ok && val != nil {
			switch v := val.(type) {
			case bool:
				return v
			case string:
				s := strings.ToLower(strings.TrimSpace(v))
				return s == "true" || s == "1" || s == "yes"
			case int:
				return v != 0
			case float64:
				return v != 0
			}
		}
	}
	return false
}

func getStringSlice(args map[string]any, keys ...string) []string {
	for _, k := range keys {
		val, ok := args[k]
		if !ok || val == nil {
			continue
		}
		switch v := val.(type) {
		case []string:
			var out []string
			for _, s := range v {
				if trimmed := strings.TrimSpace(s); trimmed != "" {
					out = append(out, trimmed)
				}
			}
			return out
		case []any:
			var out []string
			for _, item := range v {
				if trimmed := strings.TrimSpace(fmt.Sprint(item)); trimmed != "" && trimmed != "<nil>" {
					out = append(out, trimmed)
				}
			}
			return out
		case string:
			var out []string
			for _, part := range strings.Split(v, ",") {
				if trimmed := strings.TrimSpace(part); trimmed != "" {
					out = append(out, trimmed)
				}
			}
			return out
		}
	}
	return nil
}

func getStringMap(args map[string]any, key string) map[string]string {
	val, ok := args[key]
	if !ok || val == nil {
		return nil
	}
	out := make(map[string]string)
	switch v := val.(type) {
	case map[string]string:
		for mk, mv := range v {
			out[mk] = mv
		}
	case map[string]any:
		for mk, mv := range v {
			out[mk] = fmt.Sprint(mv)
		}
	}
	return out
}
