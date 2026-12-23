package cli

import (
	"sort"
	"strings"
	"unicode"
)

// FuzzySuggestion represents a ranked typo correction candidate.
type FuzzySuggestion struct {
	Candidate string
	Distance  int
	Score     int
}

// NormalizeKey lowercases s and removes common separator punctuation so
// minor formatting differences (e.g. "claude-sonnet-5.5" vs "claude-sonnet-5-5") compare closely.
func NormalizeKey(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range strings.ToLower(strings.TrimSpace(s)) {
		if unicode.IsSpace(r) || r == '-' || r == '_' || r == '.' || r == ':' || r == '/' {
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

// DamerauLevenshtein computes the rune-safe Optimal String Alignment distance
// between a and b, counting insertions, deletions, substitutions, and adjacent
// transpositions as cost 1.
func DamerauLevenshtein(a, b string) int {
	ra := []rune(strings.ToLower(a))
	rb := []rune(strings.ToLower(b))
	la, lb := len(ra), len(rb)
	if la == 0 {
		return lb
	}
	if lb == 0 {
		return la
	}

	d := make([][]int, la+1)
	for i := range d {
		d[i] = make([]int, lb+1)
		d[i][0] = i
	}
	for j := 0; j <= lb; j++ {
		d[0][j] = j
	}

	for i := 1; i <= la; i++ {
		for j := 1; j <= lb; j++ {
			cost := 1
			if ra[i-1] == rb[j-1] {
				cost = 0
			}
			del := d[i-1][j] + 1
			ins := d[i][j-1] + 1
			sub := d[i-1][j-1] + cost
			best := del
			if ins < best {
				best = ins
			}
			if sub < best {
				best = sub
			}
			if i > 1 && j > 1 && ra[i-1] == rb[j-2] && ra[i-2] == rb[j-1] {
				trans := d[i-2][j-2] + 1
				if trans < best {
					best = trans
				}
			}
			d[i][j] = best
		}
	}
	return d[la][lb]
}

// FuzzyScore ranks how strongly query matches target.
// Returns (score, true) on match where higher scores are better.
func FuzzyScore(query, target string) (int, bool) {
	q := strings.ToLower(strings.TrimSpace(query))
	t := strings.ToLower(strings.TrimSpace(target))
	if q == "" {
		return 1, true
	}
	if t == "" {
		return 0, false
	}

	if q == t {
		return 1000, true
	}
	nq := NormalizeKey(q)
	nt := NormalizeKey(t)
	if nq != "" && nq == nt {
		return 900, true
	}
	if strings.HasPrefix(t, q) {
		return 800 - minInt(len([]rune(t))-len([]rune(q)), 100), true
	}
	if nq != "" && strings.HasPrefix(nt, nq) {
		return 700 - minInt(len([]rune(nt))-len([]rune(nq)), 100), true
	}

	// Word-boundary prefix match
	if idx := wordBoundaryMatch(q, t); idx >= 0 {
		return 600 - minInt(idx*2, 100), true
	}

	// Substring match
	if idx := strings.Index(t, q); idx >= 0 {
		return 500 - minInt(idx*2, 150), true
	}
	if nq != "" {
		if idx := strings.Index(nt, nq); idx >= 0 {
			return 420 - minInt(idx*2, 150), true
		}
	}

	// Subsequence match
	if subScore, ok := subsequenceScore(q, t); ok {
		return 250 + subScore, true
	}

	return 0, false
}

func wordBoundaryMatch(query, target string) int {
	for i := 0; i < len(target); i++ {
		if i > 0 {
			prev := target[i-1]
			if prev != '-' && prev != '_' && prev != '.' && prev != ':' && prev != '/' && prev != ' ' {
				continue
			}
		}
		if strings.HasPrefix(target[i:], query) {
			return i
		}
	}
	return -1
}

func subsequenceScore(query, target string) (int, bool) {
	qr := []rune(query)
	tr := []rune(target)
	if len(qr) == 0 || len(qr) > len(tr) {
		return 0, false
	}
	qi := 0
	score := 0
	consecutive := 0
	for _, ch := range tr {
		if qi < len(qr) && ch == qr[qi] {
			qi++
			consecutive++
			score += 5 + consecutive*2
		} else {
			consecutive = 0
		}
	}
	if qi != len(qr) {
		return 0, false
	}
	gapPenalty := len(tr) - len(qr)
	if gapPenalty > 40 {
		gapPenalty = 40
	}
	return score - gapPenalty, true
}

// SuggestClosest returns up to maxResults fuzzy/edit-distance suggestions for query.
func SuggestClosest(query string, candidates []string, maxResults int) []FuzzySuggestion {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" || len(candidates) == 0 || maxResults <= 0 {
		return nil
	}
	nq := NormalizeKey(q)
	qLen := len([]rune(q))

	// Allow more edits for longer model names while keeping short slash commands tight.
	maxDist := maxInt(2, qLen/3+1)
	if qLen <= 3 {
		maxDist = 1
	} else if maxDist > 6 {
		maxDist = 6
	}

	seen := make(map[string]bool, len(candidates))
	var matches []FuzzySuggestion
	for _, cand := range candidates {
		cTrim := strings.TrimSpace(cand)
		if cTrim == "" {
			continue
		}
		lc := strings.ToLower(cTrim)
		if seen[lc] {
			continue
		}
		seen[lc] = true

		rawDist := DamerauLevenshtein(q, lc)
		normDist := DamerauLevenshtein(nq, NormalizeKey(lc))
		dist := rawDist
		if normDist < dist {
			dist = normDist
		}

		score, subMatched := FuzzyScore(q, lc)
		if dist > maxDist && !subMatched {
			continue
		}
		if !subMatched {
			score = maxInt(1, 200-dist*30)
		}
		if len([]rune(lc)) == qLen {
			score += 20
		}
		if sameRuneSet(q, lc) {
			score += 30
		}
		matches = append(matches, FuzzySuggestion{
			Candidate: cTrim,
			Distance:  dist,
			Score:     score,
		})
	}

	sort.Slice(matches, func(i, j int) bool {
		if matches[i].Distance != matches[j].Distance {
			// If one is a much stronger substring/prefix match with similar distance, prefer score.
			if absInt(matches[i].Distance-matches[j].Distance) <= 1 && matches[i].Score != matches[j].Score {
				return matches[i].Score > matches[j].Score
			}
			return matches[i].Distance < matches[j].Distance
		}
		if matches[i].Score != matches[j].Score {
			return matches[i].Score > matches[j].Score
		}
		di := absInt(len([]rune(matches[i].Candidate)) - qLen)
		dj := absInt(len([]rune(matches[j].Candidate)) - qLen)
		if di != dj {
			return di < dj
		}
		return matches[i].Candidate < matches[j].Candidate
	})

	if len(matches) > maxResults {
		matches = matches[:maxResults]
	}
	return matches
}

func sameRuneSet(a, b string) bool {
	ra := []rune(strings.ToLower(a))
	rb := []rune(strings.ToLower(b))
	if len(ra) != len(rb) {
		return false
	}
	counts := make(map[rune]int, len(ra))
	for _, r := range ra {
		counts[r]++
	}
	for _, r := range rb {
		counts[r]--
		if counts[r] < 0 {
			return false
		}
	}
	return true
}

func absInt(x int) int {
	if x < 0 {
		return -x
	}
	return x
}
