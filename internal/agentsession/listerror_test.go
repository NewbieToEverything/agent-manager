package agentsession

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/YoanWai/agent-manager/internal/testenv"
)

func TestValueEndsMatchValuePatterns(t *testing.T) {
	const (
		escapedQuote = `(?:\\+"(?:\\[^"]|[^\\])*(?:\\+"|\\?$)|\\+'(?:\\[^']|[^\\])*(?:\\+'|\\?$))`
		quotedValue  = `(?:` + escapedQuote + `|"(?:\\[\s\S]|[^"\\])*(?:"|\\?$)|'(?:\\[\s\S]|[^'\\])*(?:'|\\?$))`
	)
	const literalValue = `(?:` + quotedValue + `|[^\s"'\\][^\s]*|\\(?:[^\s"'\\][^\s]*|\s|$))`
	const secretValue = `(?:` + quotedValue + `|[^\s"'\\]|\\(?:[^"'\\]|$))(?:` + quotedValue + `|[^\s"'\\]|\\(?:[\s\S]|$))*`
	patterns := []*regexp.Regexp{
		regexp.MustCompile(`^` + quotedValue),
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
		quoted, literal, secret := valueEnds(text)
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

func TestListErrorNestedCredentials(t *testing.T) {
	for _, output := range []string{
		`{"Authorization":"auth=one"} PASSWORD="Authorization: 'nested' tail-secret" missing proxy`,
		`PASSWORD=x"Authorization: 'inner' PASSWORD="first second" missing proxy`,
		`PASSWORD=x"Authorization: 'inner' PASSWORD="outer Authorization: 'nested' first second" missing proxy`,
		`{"Authorization":"Authorization: Token first"} Cookie: session=leak-one; other=leak-two missing proxy`,
		"Authorization: --password \"first\nsecond\" missing proxy",
		`Authorization: "auth"--password "first second" missing proxy`,
	} {
		message := ListError(errors.New("list failed"), []byte(output)).Error()
		for _, secret := range []string{"first", "second", "tail-secret", "leak-one", "leak-two"} {
			if strings.Contains(message, secret) {
				t.Errorf("%q retained %q", output, secret)
			}
		}
	}
}

func TestListErrorEscapedPasswordQuotes(t *testing.T) {
	for _, output := range []string{
		`PASSWORD="first\" second" missing proxy`,
		`--password "first\" second" missing proxy`,
		`PASSWORD="first\" second\\" missing proxy`,
	} {
		for depth := 0; depth < 4; depth++ {
			message := ListError(errors.New("list failed"), []byte(output)).Error()
			if strings.Contains(message, "first") || strings.Contains(message, "second") || !strings.Contains(message, "missing proxy") {
				t.Errorf("depth %d, %q: diagnostic = %q", depth, output, message)
			}
			output = testenv.JSONString(output)
		}
	}
}

func TestListErrorEscapedSingleQuotedPasswordQuotes(t *testing.T) {
	for _, output := range []string{
		`PASSWORD='first\' second' missing proxy`,
		`--password 'first\' second' missing proxy`,
		`PASSWORD='first\' second\\' missing proxy`,
	} {
		for depth := 0; depth < 4; depth++ {
			message := ListError(errors.New("list failed"), []byte(output)).Error()
			if strings.Contains(message, "first") || strings.Contains(message, "second") || !strings.Contains(message, "missing proxy") {
				t.Errorf("depth %d, %q: diagnostic = %q", depth, output, message)
			}
			output = testenv.JSONString(output)
		}
	}
}

func TestListErrorEscapedSingleQuotedPasswordQuotesAroundWhitespace(t *testing.T) {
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
				message := ListError(errors.New("list failed"), []byte(wrap.prefix+output+wrap.suffix)).Error()
				if strings.Contains(message, "first") || strings.Contains(message, "second") || !strings.Contains(message, "missing proxy") {
					t.Errorf("depth %d, %q: diagnostic = %q", depth, wrap.prefix+output+wrap.suffix, message)
				}
			}
			output = testenv.JSONString(output)
		}
	}
}

func TestListErrorMultilineFlagAfterHeader(t *testing.T) {
	for _, header := range []string{"Authorization: Token ", "Proxy-Authorization: Token ", "Cookie: session=value; "} {
		output := header + "--password \"first\nsecond\" missing proxy"
		message := ListError(errors.New("list failed"), []byte(output)).Error()
		if strings.Contains(message, "first") || strings.Contains(message, "second") || !strings.Contains(message, "missing proxy") {
			t.Errorf("%q: diagnostic = %q", output, message)
		}
	}
}

func TestListErrorInputBudget(t *testing.T) {
	for _, size := range []int{redactionInputBytes, redactionInputBytes + 1, 16 << 20} {
		t.Run(fmt.Sprint(size), func(t *testing.T) {
			output := []byte("PASSWORD=" + strings.Repeat("x", size-len("PASSWORD= missing proxy")) + " missing proxy")
			message := ListError(errors.New("list failed token=error-secret"), output).Error()
			want := "list failed token=[REDACTED]: [output omitted after input limit]"
			if size == redactionInputBytes {
				want = "list failed token=[REDACTED]: PASSWORD=[REDACTED] missing proxy"
			}
			if message != want {
				t.Fatalf("diagnostic = %q, want %q", message, want)
			}
		})
	}
}

func TestListErrorRedactsTail(t *testing.T) {
	for _, tc := range []struct {
		name, output string
		secrets      []string
	}{
		{"URL userinfo", "proxy https://alice:proxy-pass@host/ missing proxy", []string{"alice", "proxy-pass"}},
		{"URL apostrophe", "proxy https://alice:pa'ss@host/ missing proxy", []string{"alice", "pa'ss"}},
		{"URL field boundary", `{"url":"https://host","password":"prefix@tail-secret","error":"missing proxy"}`, []string{"prefix", "tail-secret"}},
		{"serialized URL field boundary", testenv.JSONString(`{"url":"https://host","password":"prefix@tail-secret","error":"missing proxy"}`), []string{"prefix", "tail-secret"}},
		{"bearer", "Authorization: Bearer bearer-value\nmissing proxy", []string{"bearer-value"}},
		{"proxy authorization", "Proxy-Authorization: Basic encoded-credentials\nmissing proxy", []string{"encoded-credentials"}},
		{"other authorization scheme", "Authorization: Token credential-value\nmissing proxy", []string{"credential-value"}},
		{"quoted bearer", `Bearer "quoted-auth" missing proxy`, []string{"quoted-auth"}},
		{"bearer after quoted header", `Authorization: "Bearer first second" Bearer standalone-secret missing proxy`, []string{"first", "second", "standalone-secret"}},
		{"basic after quoted header", `Authorization: "Basic first second" Basic standalone-secret missing proxy`, []string{"first", "second", "standalone-secret"}},
		{"bearer crossing quoted header", `Authorization: "Bearer first" Bearer standalone-secret missing proxy`, []string{"first", "standalone-secret"}},
		{"basic crossing quoted header", `Authorization: "Basic first" Basic standalone-secret missing proxy`, []string{"first", "standalone-secret"}},
		{"serialized bearer", `Bearer \"serialized-auth\" missing proxy`, []string{"serialized-auth"}},
		{"serialized", `{"error":"config: {\"apiKey\":\"nested-secret\"} missing proxy"}`, []string{"nested-secret"}},
		{"serialized token-like key", testenv.JSONString(`{"GHP_TOKEN":"private-value","error":"missing proxy"}`), []string{"private-value"}},
		{"serialized URL", `{"error":"proxy https:\/\/alice:proxy-pass@host/ missing proxy"}`, []string{"alice", "proxy-pass"}},
		{"serialized quoted value", testenv.JSONString(`config: {"apiKey":"prefix\" suffix"} missing proxy`), []string{"prefix", "suffix"}},
		{"nested serialization", testenv.JSONString(testenv.JSONString(`config: {"apiKey":"prefix\" suffix"} missing proxy`)), []string{"prefix", "suffix"}},
		{"environment", "ACCESS_TOKEN=access-value API_KEY=key-value PASSWORD=password-value PROXY_AUTH=proxy-value missing proxy", []string{"access-value", "key-value", "password-value", "proxy-value"}},
		{"keys", "PRIVATE_KEY=private-value access_key: access-value KEY=bare-value missing proxy", []string{"private-value", "access-value", "bare-value"}},
		{"escaped pair value", `password=\"first second\" missing proxy`, []string{"first", "second"}},
		{"escaped adjacent pair value", `PASSWORD=prefix\"first second\" missing proxy`, []string{"prefix", "first", "second"}},
		{"serialized adjacent pair value", testenv.JSONString(`PASSWORD=prefix"first second" missing proxy`), []string{"prefix", "first", "second"}},
		{"nested serialized adjacent pair value", testenv.JSONString(testenv.JSONString(`PASSWORD=prefix"first second" missing proxy`)), []string{"prefix", "first", "second"}},
		{"escaped adjacent flag value", `--password prefix\"first second\" missing proxy`, []string{"prefix", "first", "second"}},
		{"escaped flag value", `--password \"first second\" missing proxy`, []string{"first", "second"}},
		{"leading backslash", `password=\slash-secret missing proxy`, []string{"slash-secret"}},
		{"unfinished quoted value", `missing proxy password="unfinished secret`, []string{"unfinished"}},
		{"unfinished bearer", `missing proxy Bearer "unfinished secret`, []string{"unfinished"}},
		{"escaped single quoted flag", `--password \'first second\' missing proxy`, []string{"first", "second"}},
		{"flags", "--password flag-password --api-key flag-key --token flag-token --secret flag-secret missing proxy", []string{"flag-password", "flag-key", "flag-token", "flag-secret"}},
		{"adjacent shell fragments", `PASSWORD=fst"middle words"end missing proxy`, []string{"fst", "middle", "words", "end"}},
		{"adjacent quoted fragments", `PASSWORD="one""two" missing proxy`, []string{"one", "two"}},
		{"flag shell fragments", `--password "one"two\ three missing proxy`, []string{"one", "two", "three"}},
		{"escaped shell spaces", `API_KEY=first\ second\ third missing proxy`, []string{"first", "second", "third"}},
		{"credential aliases", "DB_PASS=db-value auth=auth-value cookie=cookie-value session=session-value missing proxy", []string{"db-value", "auth-value", "cookie-value", "session-value"}},
		{"cookie header", "Cookie: session=cookie-one; other=cookie-two\nmissing proxy", []string{"cookie-one", "cookie-two"}},
		{"bare tokens", "sk-bare-secret ghp_bare-secret github_pat_bare-secret xoxb-bare-secret AKIAbaresecret missing proxy", []string{"sk-bare-secret", "ghp_bare-secret", "github_pat_bare-secret", "xoxb-bare-secret", "AKIAbaresecret"}},
		{"pairs", "token: token-value api-key: api-value proxy-auth: auth-value client_secret=secret-value missing proxy", []string{"token-value", "api-value", "auth-value", "secret-value"}},
		{"punctuation", "password=one,two&three;four missing proxy", []string{"one", "two", "three", "four"}},
		{"quoted", `{"token": "quoted token", "password": "escaped\" password"} password='quoted password' missing proxy`, []string{"quoted token", "escaped", "quoted password"}},
		{"query", "https://host/?token=query-value&api_key=query-key missing proxy", []string{"query-value", "query-key"}},
		{"long secret", "START token=" + strings.Repeat("secret-value", 100) + " missing proxy", []string{"secret-value"}},
		{"long log", "START " + strings.Repeat("noise ", 100) + "token=tail-secret missing proxy", []string{"START", "tail-secret"}},
		{"unicode", strings.Repeat("界", 200) + " missing proxy", nil},
		{"controls", "\r\nmissing\tproxy\x00", nil},
		{"styled key", "\x1b[31mPASSWORD\x1b[0m=styled-secret missing proxy", []string{"styled-secret"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			message := ListError(errors.New("list failed"), []byte(tc.output)).Error()
			if !strings.HasPrefix(message, "list failed: ") || !strings.Contains(message, "missing proxy") {
				t.Fatalf("lost non-secret diagnostic: %q", message)
			}
			for _, secret := range tc.secrets {
				if strings.Contains(message, secret) {
					t.Errorf("diagnostic contains %q", secret)
				}
			}
			if len(message) > len("list failed: ")+384+3 || !utf8.ValidString(message) || strings.ContainsAny(message, "\r\n\t\x1b\x00") {
				t.Errorf("diagnostic is not bounded, single-line UTF-8: %q", message)
			}
		})
	}
}

func TestListErrorQuotedHeadersKeepDiagnostic(t *testing.T) {
	for _, header := range []string{"cookie", "authorization"} {
		for _, value := range []string{"Bearer private-value", "session=private-value"} {
			output := fmt.Sprintf(`{"%s":"%s","error":"missing proxy environment"}`, header, value)
			for _, serialized := range []string{output, testenv.JSONString(output), testenv.JSONString(testenv.JSONString(output))} {
				message := ListError(errors.New("list failed"), []byte(serialized)).Error()
				if !strings.Contains(message, "missing proxy environment") || !strings.Contains(message, "[REDACTED]") || strings.Contains(message, "private-value") {
					t.Errorf("quoted %s diagnostic = %q", header, message)
				}
			}
		}
	}
}

func TestListErrorManyQuotedHeaders(t *testing.T) {
	output := strings.Repeat("{\"Authorization\":\"Bearer private-value\"}\n{\"cookie\":\"session=private-value\"}\n", 500)
	message := ListError(errors.New(output), nil).Error()
	want := strings.TrimSpace(strings.Repeat(`{"Authorization":"[REDACTED]"} {"cookie":"[REDACTED]"} `, 500))
	if message != want {
		t.Fatal("quoted headers lost their boundaries or retained a secret")
	}
}

func BenchmarkListErrorQuotedHeaders(b *testing.B) {
	for _, lines := range []int{1000, 2000} {
		b.Run(fmt.Sprint(lines), func(b *testing.B) {
			output := []byte(strings.Repeat("{\"Authorization\":\"Bearer private-value\"}\n{\"cookie\":\"session=private-value\"}\n", lines/2))
			err := errors.New("list failed")
			b.ResetTimer()
			for b.Loop() {
				ListError(err, output)
			}
		})
	}
}

func TestListErrorOtherFailures(t *testing.T) {
	for _, tc := range []struct {
		err  error
		want string
	}{
		{&exec.Error{Name: "opencode", Err: exec.ErrNotFound}, "opencode"},
		{context.DeadlineExceeded, "context deadline exceeded"},
		{errors.New("cannot start wrapper"), "cannot start wrapper"},
		{errors.New("cannot start token=error-secret"), "cannot start token=[REDACTED]"},
	} {
		message := ListError(tc.err, nil).Error()
		if !strings.Contains(message, tc.want) || strings.Contains(message, "exit status") || strings.Contains(message, "error-secret") {
			t.Errorf("diagnostic = %q, want %q without an invented exit status or secret", message, tc.want)
		}
	}
}

func TestListErrorOverlappingSecrets(t *testing.T) {
	for _, output := range []string{
		`password="Bearer " Bearer standalone-secret missing proxy`,
		`password=bearer standalone-secret missing proxy`,
	} {
		message := ListError(errors.New("list failed"), []byte(output)).Error()
		if strings.Contains(message, "standalone-secret") || !strings.HasPrefix(message, "list failed: ") {
			t.Fatalf("overlapping diagnostic = %q", message)
		}
	}
}

func TestListErrorExitStatus(t *testing.T) {
	if os.Getenv("AM_TEST_LIST_DIAGNOSTIC") == "truncated" {
		start, end := "boundary-secret PASSWORD=", " missing proxy"
		suffix := start + strings.Repeat("x", 32768-len(start)-len(end)) + end
		fmt.Fprint(os.Stderr, strings.Repeat("noise\n", 7000)+"TOKEN="+suffix)
		os.Exit(2)
	}
	if os.Getenv("AM_TEST_LIST_DIAGNOSTIC") == "exit" {
		fmt.Fprintln(os.Stdout, "stdout fallback")
		fmt.Fprintln(os.Stderr, "missing proxy token=stderr-secret")
		os.Exit(2)
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestListErrorExitStatus$")
	cmd.Env = append(os.Environ(), "AM_TEST_LIST_DIAGNOSTIC=exit")
	stdout, err := cmd.Output()
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) || exitErr.ExitCode() != 2 {
		t.Fatalf("helper error = %v, want exit code 2", err)
	}
	message := ListError(fmt.Errorf("session list: %w", err), stdout).Error()
	if message != "session list: exit status 2: missing proxy token=[REDACTED]" {
		t.Fatalf("diagnostic = %q", message)
	}
	exitErr.Stderr = []byte(" \n")
	if message := ListError(err, stdout).Error(); message != "exit status 2: stdout fallback" {
		t.Fatalf("stdout fallback diagnostic = %q", message)
	}
	cmd = exec.Command(os.Args[0], "-test.run=^TestListErrorExitStatus$")
	cmd.Env = append(os.Environ(), "AM_TEST_LIST_DIAGNOSTIC=truncated")
	stdout, err = cmd.Output()
	if !errors.As(err, &exitErr) || exitErr.ExitCode() != 2 {
		t.Fatalf("truncated helper error = %v, want exit code 2", err)
	}
	if message := ListError(err, stdout).Error(); message != "exit status 2: [stderr omitted after truncation]" {
		t.Fatalf("truncated stderr diagnostic = %q", message)
	}
}
