package app

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

const maxSubjectLen = 72

var (
	thinkBlockRe   = regexp.MustCompile(`(?is)<think\b[^>]*>.*?</think[^>]*>`)
	thinkOpenRe    = regexp.MustCompile(`(?i)<think\b`)
	thinkCloseRe   = regexp.MustCompile(`(?i)</think[^>]*>`)
	conventionalRe = regexp.MustCompile(`(?i)^(feat|fix|chore|docs|style|refactor|perf|test|build|ci|revert)(\([^)]*\))?!?:\s*`)
	numberingRe    = regexp.MustCompile(`^\d+[.)]\s*`)
	bulletRe       = regexp.MustCompile(`^[-*](?:\s+|$)`)
	headingRe      = regexp.MustCompile(`^#{1,6}(?:\s+|$)`)
	fenceRe        = regexp.MustCompile("^\\s*```[^`]*$")
	apostropheRe   = regexp.MustCompile(`(\pL)'(\pL)`)
)

// cleanSubjects turns raw model output into commit subjects that satisfy the
// style rules. Lines that cannot be salvaged are dropped.
func cleanSubjects(raw string) []string {
	raw = stripThinking(raw)
	seen := make(map[string]struct{})
	var subjects []string
	for _, line := range strings.Split(raw, "\n") {
		if fenceRe.MatchString(line) {
			continue
		}
		subject, ok := cleanLine(line)
		if !ok {
			continue
		}
		key := strings.ToLower(subject)
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		subjects = append(subjects, subject)
	}
	return subjects
}

// stripThinking removes reasoning blocks. A stray closing tag drops everything
// before it; an unclosed opening tag drops everything after it.
func stripThinking(raw string) string {
	raw = thinkBlockRe.ReplaceAllString(raw, "")
	if locs := thinkCloseRe.FindAllStringIndex(raw, -1); len(locs) > 0 {
		raw = raw[locs[len(locs)-1][1]:]
	}
	if loc := thinkOpenRe.FindStringIndex(raw); loc != nil {
		raw = raw[:loc[0]]
	}
	return raw
}

// cleanLine cleans one line of model output and reports whether it is a valid
// subject. Lines ending in a colon are preamble, not subjects.
func cleanLine(line string) (string, bool) {
	line = trimEdges(scrubChars(line))
	line = stripDecorations(line)
	line = conventionalRe.ReplaceAllString(line, "")
	line = strings.TrimRightFunc(trimEdges(line), func(r rune) bool {
		return r == '.' || edgeRune(r)
	})
	if line == "" || strings.HasSuffix(line, ":") || utf8.RuneCountInString(line) > maxSubjectLen {
		return "", false
	}
	return capitalize(line), true
}

var errSubjectLength = fmt.Errorf("subject must be 1-%d characters", maxSubjectLen)

// cleanInput validates a user-typed subject. Unlike model output, a
// Conventional Commit prefix is rejected rather than silently stripped.
func cleanInput(line string) (string, error) {
	if !utf8.ValidString(line) {
		return "", errors.New("subject must be valid UTF-8")
	}
	if hasUnsafeRune(line) {
		return "", errors.New("subject must not contain control or invisible characters")
	}
	if m := conventionalRe.FindString(trimEdges(line)); m != "" {
		return "", fmt.Errorf("remove the %q prefix", strings.TrimSpace(m))
	}
	if strings.HasSuffix(trimEdges(line), ":") {
		return "", errors.New("subject must not end with a colon")
	}
	subject, ok := cleanLine(line)
	if !ok {
		return "", errSubjectLength
	}
	return subject, nil
}

// edgeRune reports whether r is whitespace or a zero-width joiner, which are
// invisible at either end of a subject.
func edgeRune(r rune) bool {
	return unicode.IsSpace(r) || r == '\u200c' || r == '\u200d'
}

func trimEdges(s string) string {
	return strings.TrimFunc(s, edgeRune)
}

// scrubChars keeps a subject on one display line: embedded breaks and tabs
// become spaces, and control or spoofing invisible runes are dropped.
func scrubChars(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		switch {
		case r == '\r' || r == '\n' || r == '\t' || r == '\u2028' || r == '\u2029':
			b.WriteByte(' ')
		case unsafeRune(r):
			// drop
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// unsafeRune reports whether r is a control or line-separator rune or an
// invisible format rune that can spoof how a subject looks. ZWNJ and ZWJ stay
// valid because several scripts and emoji sequences need them.
func unsafeRune(r rune) bool {
	if unicode.IsControl(r) || r == '\u2028' || r == '\u2029' {
		return true
	}
	if r == '\u200c' || r == '\u200d' {
		return false
	}
	return unicode.Is(unicode.Cf, r)
}

// hasUnsafeRune reports whether s contains a control or spoofing rune,
// including line breaks and tabs.
func hasUnsafeRune(s string) bool {
	for _, r := range s {
		if unsafeRune(r) {
			return true
		}
	}
	return false
}

func stripDecorations(line string) string {
	for {
		previous := line
		line = strings.TrimSpace(line)
		line = bulletRe.ReplaceAllString(line, "")
		line = numberingRe.ReplaceAllString(line, "")
		line = headingRe.ReplaceAllString(line, "")
		line = stripWrapper(line)
		if line == previous {
			return line
		}
	}
}

// stripWrapper removes one pair of quotes, backticks or asterisks around the
// whole line. Marks that only touch an end, as in "`foo` calls `bar`" or
// "dist/*", belong to the subject and stay.
func stripWrapper(line string) string {
	if strings.Trim(line, "\"'`*") == "" {
		return ""
	}
	mark := line[:1]
	if !strings.Contains("\"'`*", mark) {
		return line
	}
	if strings.HasPrefix(line, "**") {
		mark = "**"
	}
	if len(line) < 2*len(mark) || !strings.HasSuffix(line, mark) {
		return line
	}
	inner := line[len(mark) : len(line)-len(mark)]
	// A mark right after text closes the opening one before the line ends;
	// after a space it opens a nested pair. Apostrophes do neither.
	probe := inner
	if mark == "'" {
		probe = apostropheRe.ReplaceAllString(inner, "$1$2")
	}
	if i := strings.Index(probe, mark); i > 0 && probe[i-1] != ' ' {
		return line
	}
	return inner
}

func capitalize(s string) string {
	r, size := utf8.DecodeRuneInString(s)
	if r == utf8.RuneError && size <= 1 {
		return s
	}
	return string(unicode.ToUpper(r)) + s[size:]
}
