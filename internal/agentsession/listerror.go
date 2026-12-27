package agentsession

import (
	"encoding/json"
	"errors"
	"os/exec"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/charmbracelet/x/ansi"
)

// Cache value endpoints so overlapping credentials never rescan the same suffix.
func valueEnds(text string) (quoted, literal, secret []int) {
	quoted = make([]int, len(text)+1)
	literal = make([]int, len(text)+1)
	secret = make([]int, len(text)+1)
	continued := make([]int, len(text)+1)
	continued[len(text)] = len(text)
	depth := jsonDepth(text)
	double := quoteEnds(text, '"', 0)
	single := quoteEnds(text, '\'', depth)
	escapedDouble := escapedQuoteEnds(text, '"')
	escapedSingle := escapedQuoteEnds(text, '\'')
	wordEnd, nextNonSlash := len(text), len(text)
	for index := len(text) - 1; index >= 0; index-- {
		char := text[index]
		if char != '\\' {
			nextNonSlash = index
		}
		if valueSpace(char) {
			wordEnd = index
		}
		switch char {
		case '"':
			quoted[index] = double[index+1]
		case '\'':
			quoted[index] = single[index+1]
		case '\\':
			if nextNonSlash < len(text) {
				switch text[nextNonSlash] {
				case '"':
					quoted[index] = escapedDouble[index]
				case '\'':
					quoted[index] = escapedSingle[index]
				}
			}
		}
		afterEscape := index + 1
		if char == '\\' && afterEscape < len(text) {
			_, width := utf8.DecodeRuneInString(text[afterEscape:])
			afterEscape += width
		}
		plain := char != '"' && char != '\'' && char != '\\' && !valueSpace(char)
		switch {
		case quoted[index] != 0:
			continued[index] = continued[quoted[index]]
			literal[index] = quoted[index]
		case plain:
			continued[index] = continued[index+1]
			literal[index] = wordEnd
		case char == '\\':
			continued[index] = continued[afterEscape]
			if index+1 == len(text) {
				literal[index] = len(text)
			} else if valueSpace(text[index+1]) {
				literal[index] = index + 2
			} else if text[index+1] != '"' && text[index+1] != '\'' && text[index+1] != '\\' {
				literal[index] = wordEnd
			}
		default:
			continued[index] = index
		}
		if quoted[index] != 0 || plain || char == '\\' && (index+1 == len(text) || text[index+1] != '"' && text[index+1] != '\'' && text[index+1] != '\\') {
			secret[index] = continued[index]
		}
	}
	return quoted, literal, secret
}

func jsonDepth(text string) int {
	depth := 0
	text = strings.TrimSpace(text)
	for len(text) >= 2 && text[0] == '"' && text[len(text)-1] == '"' {
		var decoded string
		if err := json.Unmarshal([]byte(text), &decoded); err != nil {
			break
		}
		depth++
		text = decoded
	}
	return depth
}

func quoteEnds(text string, quote byte, depth int) []int {
	ends := make([]int, len(text)+1)
	ends[len(text)] = len(text)
	for index := len(text) - 1; index >= 0; index-- {
		ends[index] = ends[index+1]
		if text[index] == '\\' {
			next := index + 1
			if next < len(text) {
				_, width := utf8.DecodeRuneInString(text[next:])
				next += width
			}
			ends[index] = ends[next]
		} else if text[index] == quote && !serializedSingleQuote(text, index, quote, depth) {
			ends[index] = index + 1
		}
	}
	return ends
}

// JSON serialization doubles backslashes and leaves single quotes unescaped.
func serializedSingleQuote(text string, index int, quote byte, depth int) bool {
	if quote != '\'' || depth == 0 {
		return false
	}
	slashes := 0
	for index > 0 && text[index-1] == '\\' {
		index--
		slashes++
	}
	return slashes>>depth&1 == 1 || slashes%2 == 1
}

func escapedQuoteEnds(text string, quote byte) []int {
	ends := make([]int, len(text)+1)
	next := make(map[int]int)
	for index := len(text) - 1; index >= 0; index-- {
		if text[index] != quote {
			continue
		}
		start := index
		for start > 0 && text[start-1] == '\\' {
			start--
		}
		for slash := start; slash < index; slash++ {
			end := next[index-slash]
			if end == 0 {
				end = len(text)
			}
			ends[slash] = end
		}
		width := index - start + 1
		// Each serialization doubles backslashes and adds one before a double quote.
		next[(width&-width)-1] = index + 1
		index = start
	}
	return ends
}

func valueSpace(char byte) bool {
	return char == ' ' || char == '\t' || char == '\n' || char == '\f' || char == '\r'
}

const redactionInputBytes = 128 << 10

const secretKey = `[a-z0-9_.-]*(?:token|secret|password|passwd|pwd|(?:api[ _-]?)?key|authorization|proxy[ _-]?auth|credential|bearer|pass|auth|cookie|session)[a-z0-9_.-]*`

var (
	escapes       = strings.NewReplacer(`\\`, `\`, `\"`, `"`, `\/`, `/`, `\'`, `'`)
	urlUserinfo   = regexp.MustCompile(`(?i)([a-z][a-z0-9+.-]*://)[^\s/?#"\\]*@`)
	authValue     = regexp.MustCompile(`(?i)\b((?:bearer|basic)\s+)`)
	authHeader    = regexp.MustCompile(`(?i)((?:proxy[-_])?authorization[ \t]*[:=][ \t]*|(?:set[-_])?cookie[ \t]*:[ \t]*)`)
	quotedHeader  = regexp.MustCompile(`(?i)(\\*["'](?:proxy[-_])?authorization\\*["'][ \t]*[:=][ \t]*|\\*["'](?:set[-_])?cookie\\*["'][ \t]*:[ \t]*)`)
	quotedSecret  = regexp.MustCompile(`(?i)(["']` + secretKey + `["']\s*[:=]\s*)`)
	secretPair    = regexp.MustCompile(`(?i)(` + secretKey + `\s*[:=]\s*)`)
	secretFlag    = regexp.MustCompile(`(?i)(--?` + secretKey + `[ \t]+)`)
	bareToken     = regexp.MustCompile(`(?i)\b(?:sk-|gh[a-z]_|github_pat_|xox[a-z]-|AKIA)[^\s"'\\]+`)
	omittedStderr = regexp.MustCompile(`\n\.\.\. omitting [0-9]+ bytes \.\.\.\n`)
)

// listFailure is why a CLI's own command could not list its conversations,
// in words the user needs to read.
type listFailure struct{ reason string }

func (f listFailure) Error() string { return f.reason }

// ListError turns a failed session-list subprocess into a bounded, redacted
// listFailure, for the CLIs that list their conversations through a command
// of their own.
func ListError(err error, stdout []byte) error {
	output := stdout
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) && len(strings.TrimSpace(string(exitErr.Stderr))) != 0 {
		output = exitErr.Stderr
		// The omitted middle may hold the key needed to redact the retained suffix.
		if omittedStderr.Match(output) {
			output = []byte("[stderr omitted after truncation]")
		}
	}
	if len(output) > redactionInputBytes {
		output = []byte("[output omitted after input limit]")
	}
	redact := func(text string) string {
		text = ansi.Strip(text)
		// Redact before unescaping so quotes inside a secret cannot end its value.
		for {
			if len(text) > redactionInputBytes {
				return "[diagnostic omitted after input limit]"
			}
			// Overlapping matches must not erase a key before its value is redacted.
			masked := make([]bool, len(text))
			quotedEnds, literalEnds, secretEnds := valueEnds(text)
			lineEnds := make([]int, len(text)+1)
			lineEnd := len(text)
			for index := len(text); index >= 0; index-- {
				if index < len(text) && (text[index] == '\r' || text[index] == '\n') {
					lineEnd = index
				}
				lineEnds[index] = lineEnd
			}
			var headers, headerMatches [][]int
			for _, pattern := range []*regexp.Regexp{authHeader, quotedHeader} {
				skipUntil := 0
				for _, match := range pattern.FindAllStringSubmatchIndex(text, -1) {
					start := match[3]
					end := quotedEnds[start]
					if end == 0 && pattern == authHeader {
						if lineEnds[start] == start && start > 0 && (text[start-1] == ' ' || text[start-1] == '\t') {
							start--
						}
						end = lineEnds[start]
					}
					if end <= start {
						continue
					}
					match[1], match[3] = end, start
					headerMatches = append(headerMatches, match)
					if match[0] >= skipUntil {
						headers = append(headers, match)
						skipUntil = end
					}
				}
			}
			headerEnds := make([]int, len(text))
			for _, header := range headers {
				for index := header[3]; index < header[1]; index++ {
					if headerEnds[index] == 0 || header[1] < headerEnds[index] {
						headerEnds[index] = header[1]
					}
				}
			}
			coverage := make([]int, len(text)+1)
			mask := func(matchStart, start, end int, clipHeader bool) {
				if boundary := headerEnds[matchStart]; clipHeader && boundary != 0 {
					end = min(end, boundary)
				}
				if start < end {
					coverage[start]++
					coverage[end]--
				}
			}
			for _, header := range headerMatches {
				mask(header[0], header[3], header[1], true)
			}
			for _, match := range urlUserinfo.FindAllStringSubmatchIndex(text, -1) {
				mask(match[0], match[3], match[1]-1, true)
			}
			for _, pattern := range []*regexp.Regexp{quotedSecret, secretPair, secretFlag, authValue} {
				for _, match := range pattern.FindAllStringSubmatchIndex(text, -1) {
					matchStart := match[0]
					if pattern == secretFlag && matchStart != 0 {
						if !strings.ContainsRune(" \t\n\f\r\"'", rune(text[matchStart-1])) {
							continue
						}
						matchStart--
						if headerEnds[matchStart] == match[0] {
							matchStart = match[0]
						}
					}
					start := match[1]
					end := secretEnds[start]
					if pattern == quotedSecret {
						end = literalEnds[start]
					}
					clipHeader := pattern != secretFlag || headerEnds[matchStart] != lineEnds[matchStart]
					mask(matchStart, start, end, clipHeader)
				}
			}
			depth := 0
			for index := range masked {
				depth += coverage[index]
				masked[index] = depth > 0
			}
			// Keep header delimiters so decoding passes retain the value boundary.
			for _, header := range headers {
				start, end := header[3], header[1]
				value := text[start:end]
				quoted := strings.TrimLeft(value, `\`)
				if quoted == "" || quoted[0] != '"' && quoted[0] != '\'' {
					continue
				}
				width := len(value) - len(quoted) + 1
				if len(value) < 2*width || value[:width] != value[len(value)-width:] {
					continue
				}
				for index := 0; index < width; index++ {
					masked[start+index], masked[end-index-1] = false, false
				}
			}
			var redacted strings.Builder
			for index := 0; index < len(text); index++ {
				if !masked[index] {
					redacted.WriteByte(text[index])
				} else if index == 0 || !masked[index-1] {
					redacted.WriteString("[REDACTED]")
				}
			}
			text = redacted.String()
			unescaped := escapes.Replace(text)
			if unescaped == text {
				break
			}
			text = unescaped
		}
		// Token-like field names must survive decoding until their values are masked.
		text = bareToken.ReplaceAllString(text, "[REDACTED]")
		text = strings.Map(func(char rune) rune {
			if unicode.IsControl(char) {
				return ' '
			}
			return char
		}, text)
		return strings.Join(strings.Fields(text), " ")
	}
	detail := redact(string(output))
	// Keep the final 384 bytes so the failure survives verbose startup logs in MCP errors.
	const tailBytes = 384
	if len(detail) > tailBytes {
		detail = detail[len(detail)-tailBytes:]
		for !utf8.RuneStart(detail[0]) {
			detail = detail[1:]
		}
		detail = "..." + detail
	}
	message := redact(err.Error())
	if detail != "" {
		message += ": " + detail
	}
	return listFailure{message}
}
