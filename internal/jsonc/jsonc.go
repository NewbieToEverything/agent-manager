// Package jsonc turns the JSON some CLIs keep their settings in, with comments
// and trailing commas, into plain JSON.
package jsonc

import "errors"

// StripComments blanks the // and /* */ comments, leaving strings and line
// numbers as they were. A /* that never closes runs to the end, and closed is
// false.
func StripComments(data []byte) (out []byte, closed bool) {
	out, closed = make([]byte, len(data)), true
	copy(out, data)
	inString, escaped := false, false
	for i := 0; i < len(out); i++ {
		switch {
		case inString:
			switch {
			case escaped:
				escaped = false
			case out[i] == '\\':
				escaped = true
			case out[i] == '"':
				inString = false
			}
		case out[i] == '"':
			inString = true
		case out[i] == '/' && i+1 < len(out) && out[i+1] == '/':
			for ; i < len(out) && out[i] != '\n'; i++ {
				out[i] = ' '
			}
		case out[i] == '/' && i+1 < len(out) && out[i+1] == '*':
			end := i + 2
			for end+1 < len(out) && (out[end] != '*' || out[end+1] != '/') {
				end++
			}
			closed = end+1 < len(out)
			for stop := min(end+2, len(out)); i < stop; i++ {
				if out[i] != '\n' {
					out[i] = ' '
				}
			}
			i--
		}
	}
	return out, closed
}

// StripTrailingCommas blanks a comma that closes a list or object.
func StripTrailingCommas(data []byte) []byte {
	out := make([]byte, len(data))
	copy(out, data)
	inString, escaped := false, false
	for i := 0; i < len(out); i++ {
		switch {
		case inString:
			switch {
			case escaped:
				escaped = false
			case out[i] == '\\':
				escaped = true
			case out[i] == '"':
				inString = false
			}
		case out[i] == '"':
			inString = true
		case out[i] == ',':
			next := i + 1
			for next < len(out) && (out[next] == ' ' || out[next] == '\t' || out[next] == '\n' || out[next] == '\r') {
				next++
			}
			if next < len(out) && (out[next] == ']' || out[next] == '}') {
				out[i] = ' '
			}
		}
	}
	return out
}

// Plain takes out the comments and trailing commas that CLIs accept in their
// configs. A comment that never closes is refused, since callers write the
// result back without it.
func Plain(data []byte) ([]byte, error) {
	plain, closed := StripComments(data)
	if !closed {
		return nil, errors.New("a /* comment never closes")
	}
	return StripTrailingCommas(plain), nil
}
