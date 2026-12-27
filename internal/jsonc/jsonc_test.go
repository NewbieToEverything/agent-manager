package jsonc

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestStripCommentsKeepsStrings(t *testing.T) {
	in := "{\"a\": \"// not a comment\", /* gone */ \"b\": \"/* kept */\" // gone\n, \"c\": \"\\\"//\"}"
	var got map[string]string
	plain, closed := StripComments([]byte(in))
	if err := json.Unmarshal(plain, &got); err != nil || !closed {
		t.Fatalf("stripped %q, closed %v: %v", plain, closed, err)
	}
	if got["a"] != "// not a comment" || got["b"] != "/* kept */" || got["c"] != `"//` {
		t.Fatalf("strings = %v", got)
	}
}

func TestStripCommentsReportsOneThatNeverCloses(t *testing.T) {
	plain, closed := StripComments([]byte("{} /* unfinished *"))
	if closed || strings.TrimSpace(string(plain)) != "{}" {
		t.Fatalf("stripped %q, closed %v; want the object alone and an open comment", plain, closed)
	}
}

func TestStripTrailingCommasKeepsStrings(t *testing.T) {
	in := "{\"a\": \",]\", \"b\": [\"x\", \"\\\",}\",\n], \"c\": {\"d\": \"y\", },}"
	var got struct {
		A string
		B []string
		C map[string]string
	}
	if err := json.Unmarshal(StripTrailingCommas([]byte(in)), &got); err != nil {
		t.Fatalf("stripped %q: %v", StripTrailingCommas([]byte(in)), err)
	}
	if got.A != ",]" || len(got.B) != 2 || got.B[1] != `",}` || got.C["d"] != "y" {
		t.Fatalf("values = %+v", got)
	}
}
