package clis

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/YoanWai/agent-manager/internal/testenv"
)

// mayName are the files outside the folders that name a CLI, and why.
var mayName = map[string]string{
	"internal/cli/cli.go":             "help text gives examples",
	"internal/mcpserver/mcpserver.go": "tool descriptions give examples",
	"internal/git/git.go":             "skips a directory a repository can hold",
	"internal/ui/session/editor.go":   "Cursor is an editor too",
	"internal/clitest/models.go":      "test helper",
	"internal/testenv/testenv.go":     "test helper",
	"internal/testfixture/fixture.go": "test helper",
}

// otherMeanings are names the code has another use for, the terminal's cursor
// and a command to run, so only a string that holds nothing else counts.
var otherMeanings = map[string]bool{"cursor": true, "cmd": true}

var wordEdge = regexp.MustCompile(`([a-z0-9])([A-Z])|_`)

func splitWords(text string) string { return wordEdge.ReplaceAllString(text, "$1 $2") }

// A CLI named in shared code is a special case a new CLI would have to be
// added to, so the shared code asks for a step by its field instead.
func TestNoCLIIsNamedOutsideItsFolder(t *testing.T) {
	cfg, err := Default()
	testenv.Must(t, err)
	var names []string
	gap := strings.NewReplacer("-", "[- ]?", " ", "[- ]?")
	for name, cli := range cfg.CLIs {
		for _, word := range []string{name, strings.Fields(cli.Command)[0], cli.Label} {
			if otherMeanings[word] {
				names = append(names, `"`+word+`"`)
			} else {
				names = append(names, `\b`+gap.Replace(splitWords(word))+`\b`)
			}
		}
	}
	named := regexp.MustCompile(`(?i)` + strings.Join(names, "|"))
	nameByText := map[string]string{}
	namedIn := func(text string) string {
		name, known := nameByText[text]
		if !known {
			name = named.FindString(splitWords(text))
			nameByText[text] = name
		}
		return name
	}
	root, err := filepath.Abs("..")
	testenv.Must(t, err)
	found := map[string]bool{}
	testenv.Must(t, filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		file := filepath.ToSlash(strings.TrimPrefix(path, root+string(filepath.Separator)))
		if entry.IsDir() {
			if path != root && (strings.HasPrefix(entry.Name(), ".") || file == "clis" || entry.Name() == "testdata") {
				return fs.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(file, ".go") || strings.HasSuffix(file, "_test.go") {
			return nil
		}
		set := token.NewFileSet()
		source, err := parser.ParseFile(set, path, nil, 0)
		if err != nil {
			return err
		}
		ast.Inspect(source, func(node ast.Node) bool {
			var text string
			switch node := node.(type) {
			case *ast.ImportSpec:
				return false
			case *ast.BasicLit:
				if node.Kind == token.STRING {
					text = node.Value
				}
			case *ast.Ident:
				text = node.Name
			}
			name := namedIn(text)
			if name == "" {
				return true
			}
			found[file] = true
			if mayName[file] == "" {
				t.Errorf("%s:%d names %s, which belongs in its folder under clis/", file, set.Position(node.Pos()).Line, name)
			}
			return true
		})
		return nil
	}))
	for file := range mayName {
		if !found[file] {
			t.Errorf("%s names no CLI any more: take it off mayName", file)
		}
	}
}
