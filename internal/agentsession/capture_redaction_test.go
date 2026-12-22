package agentsession

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"testing"
)

func TestOpencodeValueEndsMatchValuePatterns(t *testing.T) {
	const (
		opencodeEscapedQuote = `(?:\\+"(?:\\[^"]|[^\\])*(?:\\+"|\\?$)|\\+'(?:\\[^']|[^\\])*(?:\\+'|\\?$))`
		opencodeQuotedValue  = `(?:` + opencodeEscapedQuote + `|"(?:\\[\s\S]|[^"\\])*(?:"|\\?$)|'(?:\\[\s\S]|[^'\\])*(?:'|\\?$))`
	)
	const literalValue = `(?:` + opencodeQuotedValue + `|[^\s"'\\][^\s]*|\\(?:[^\s"'\\][^\s]*|\s|$))`
	const secretValue = `(?:` + opencodeQuotedValue + `|[^\s"'\\]|\\(?:[^"'\\]|$))(?:` + opencodeQuotedValue + `|[^\s"'\\]|\\(?:[\s\S]|$))*`
	patterns := []*regexp.Regexp{
		regexp.MustCompile(`^` + opencodeQuotedValue),
		regexp.MustCompile(`^` + literalValue),
		regexp.MustCompile(`^` + secretValue),
	}
	for _, text := range []string{
		`plain`, `"one"two`, `"one""two"`, `'one'"two"`, `"unfinished`,
		`prefix\"first second\"`, `\\"first second\\"`, `\'first second\'`,
		`first\ second\ third`, "slash\\", "slash\\\nnext", "tab\tform\freturn\rvertical\v",
		`"escaped\" quote"`, "quoted\\界 tail", `"界\" suffix"`,
		`PASSWORD=x"Authorization: 'inner' PASSWORD="first second" missing proxy`,
	} {
		quoted, literal, secret := opencodeValueEnds(text)
		ends := [][]int{quoted, literal, secret}
		for start := range text {
			for index, pattern := range patterns {
				want := 0
				if match := pattern.FindStringIndex(text[start:]); match != nil {
					want = start + match[1]
				}
				if got := ends[index][start]; got != want {
					t.Fatalf("%q at %d, pattern %d: end = %d, want %d", text, start, index, got, want)
				}
			}
		}
	}
}

func TestOpencodeListErrorNestedCredentials(t *testing.T) {
	for _, output := range []string{
		`{"Authorization":"auth=one"} PASSWORD="Authorization: 'nested' tail-secret" missing proxy`,
		`PASSWORD=x"Authorization: 'inner' PASSWORD="first second" missing proxy`,
		`PASSWORD=x"Authorization: 'inner' PASSWORD="outer Authorization: 'nested' first second" missing proxy`,
		`{"Authorization":"Authorization: Token first"} Cookie: session=leak-one; other=leak-two missing proxy`,
		"Authorization: --password \"first\nsecond\" missing proxy",
		`Authorization: "auth"--password "first second" missing proxy`,
	} {
		message := opencodeListError(errors.New("list failed"), []byte(output)).Error()
		for _, secret := range []string{"first", "second", "tail-secret", "leak-one", "leak-two"} {
			if strings.Contains(message, secret) {
				t.Errorf("%q retained %q", output, secret)
			}
		}
	}
}

func TestOpencodeListErrorEscapedPasswordQuotes(t *testing.T) {
	for _, output := range []string{
		`PASSWORD="first\" second" missing proxy`,
		`--password "first\" second" missing proxy`,
		`PASSWORD="first\" second\\" missing proxy`,
	} {
		for depth := 0; depth < 4; depth++ {
			message := opencodeListError(errors.New("list failed"), []byte(output)).Error()
			if strings.Contains(message, "first") || strings.Contains(message, "second") || !strings.Contains(message, "missing proxy") {
				t.Errorf("depth %d, %q: diagnostic = %q", depth, output, message)
			}
			output = jsonString(output)
		}
	}
}

func TestOpencodeListErrorEscapedSingleQuotedPasswordQuotes(t *testing.T) {
	for _, output := range []string{
		`PASSWORD='first\' second' missing proxy`,
		`--password 'first\' second' missing proxy`,
		`PASSWORD='first\' second\\' missing proxy`,
	} {
		for depth := 0; depth < 4; depth++ {
			message := opencodeListError(errors.New("list failed"), []byte(output)).Error()
			if strings.Contains(message, "first") || strings.Contains(message, "second") || !strings.Contains(message, "missing proxy") {
				t.Errorf("depth %d, %q: diagnostic = %q", depth, output, message)
			}
			output = jsonString(output)
		}
	}
}

func TestOpencodeListErrorEscapedSingleQuotedPasswordQuotesAroundWhitespace(t *testing.T) {
	for _, output := range []string{
		`PASSWORD='first\' second' missing proxy`,
		`--password 'first\' second' missing proxy`,
		`PASSWORD='first\' second\\' missing proxy`,
	} {
		for depth := 0; depth < 4; depth++ {
			for _, wrap := range []struct{ prefix, suffix string }{
				{"", "\n"},
				{"", "\r\n"},
				{" ", ""},
				{"", " "},
				{" \t", "\n"},
			} {
				message := opencodeListError(errors.New("list failed"), []byte(wrap.prefix+output+wrap.suffix)).Error()
				if strings.Contains(message, "first") || strings.Contains(message, "second") || !strings.Contains(message, "missing proxy") {
					t.Errorf("depth %d, %q: diagnostic = %q", depth, wrap.prefix+output+wrap.suffix, message)
				}
			}
			output = jsonString(output)
		}
	}
}

func TestOpencodeListErrorMultilineFlagAfterHeader(t *testing.T) {
	for _, header := range []string{"Authorization: Token ", "Proxy-Authorization: Token ", "Cookie: session=value; "} {
		output := header + "--password \"first\nsecond\" missing proxy"
		message := opencodeListError(errors.New("list failed"), []byte(output)).Error()
		if strings.Contains(message, "first") || strings.Contains(message, "second") || !strings.Contains(message, "missing proxy") {
			t.Errorf("%q: diagnostic = %q", output, message)
		}
	}
}

func TestOpencodeListErrorInputBudget(t *testing.T) {
	for _, size := range []int{opencodeRedactionInputBytes, opencodeRedactionInputBytes + 1, 16 << 20} {
		t.Run(fmt.Sprint(size), func(t *testing.T) {
			output := []byte("PASSWORD=" + strings.Repeat("x", size-len("PASSWORD= missing proxy")) + " missing proxy")
			message := opencodeListError(errors.New("list failed token=error-secret"), output).Error()
			want := "list failed token=[REDACTED]: [output omitted after input limit]"
			if size == opencodeRedactionInputBytes {
				want = "list failed token=[REDACTED]: PASSWORD=[REDACTED] missing proxy"
			}
			if message != want {
				t.Fatalf("diagnostic = %q, want %q", message, want)
			}
		})
	}
}
