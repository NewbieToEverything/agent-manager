package update_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/YoanWai/agent-manager/internal/cli"
	"github.com/YoanWai/agent-manager/internal/update"
	"github.com/sigstore/sigstore-go/pkg/root"

	"github.com/YoanWai/agent-manager/internal/testenv"
)

const commandNightly = "nightly-1234abcd"

type commandTarget struct {
	Archive            []byte          `json:"archive"`
	Stable             json.RawMessage `json:"v0.49.0"`
	Nightly            json.RawMessage `json:"nightly-1234abcd"`
	StableWrongSigner  json.RawMessage `json:"v0.49.0_wrong_signer"`
	NightlyWrongSigner json.RawMessage `json:"nightly-1234abcd_wrong_signer"`
}

func loadCommandFixtures(t *testing.T) (commandTarget, json.RawMessage) {
	t.Helper()
	raw, err := os.ReadFile("testdata/update-command-signatures.json")
	testenv.Must(t, err)
	var all map[string]json.RawMessage
	testenv.Must(t, json.Unmarshal(raw, &all))
	var target commandTarget
	testenv.Must(t, json.Unmarshal(all[runtime.GOOS+"_"+runtime.GOARCH], &target))
	return target, all["trusted_root"]
}

func TestUpdateCommandProcess(t *testing.T) {
	marker := -1
	for index, arg := range os.Args {
		if arg == "--" {
			marker = index
			break
		}
	}
	if marker < 0 {
		return
	}
	args := os.Args[marker+1:]
	base, version, configDir := args[0], args[1], args[2]
	*update.TestReleasesURL = base + "/releases?page=1"
	*update.TestDownloadBase = base + "/download"
	*update.TestAttestationsBase = base + "/attestations"
	_, trusted := loadCommandFixtures(t)
	*update.TestTrustedMaterial = func(context.Context) (root.TrustedMaterial, error) { return root.NewTrustedRootFromJSON(trusted) }
	err := cli.Commands(version, nil)["update"](args[3:], nil, configDir)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	os.Exit(0)
}

func runUpdateCommand(t *testing.T, executable, base, version, configDir string, args ...string) (string, error) {
	t.Helper()
	commandArgs := []string{"-test.run=^TestUpdateCommandProcess$", "--", base, version, configDir}
	command := exec.Command(executable, append(commandArgs, args...)...)
	var stdout, stderr bytes.Buffer
	command.Stdout, command.Stderr = &stdout, &stderr
	err := command.Run()
	for _, arg := range args {
		if arg == "--json" && err == nil && !json.Valid(stdout.Bytes()) {
			t.Fatalf("JSON command stdout = %q, stderr = %q", stdout.String(), stderr.String())
		}
	}
	return stdout.String() + stderr.String(), err
}

func copyUpdateCommand(t *testing.T, managed bool) string {
	t.Helper()
	executable, err := os.Executable()
	testenv.Must(t, err)
	source, err := os.Open(executable)
	testenv.Must(t, err)
	defer source.Close()
	dir := t.TempDir()
	if managed {
		dir = filepath.Join(dir, "Caskroom", "agent-manager", "0.49.0")
		testenv.Must(t, os.MkdirAll(dir, 0o755))
	}
	name := "agent-manager"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	target := filepath.Join(dir, name)
	dest, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY, 0o755)
	testenv.Must(t, err)
	_, copyErr := io.Copy(dest, source)
	closeErr := dest.Close()
	if copyErr != nil {
		t.Fatal(copyErr)
	}
	if closeErr != nil {
		t.Fatal(closeErr)
	}
	return target
}

func updateCommandDigest(t *testing.T, executable string) []byte {
	t.Helper()
	file, err := os.Open(executable)
	testenv.Must(t, err)
	defer file.Close()
	digest := sha256.New()
	if _, err := io.Copy(digest, file); err != nil {
		t.Fatal(err)
	}
	return digest.Sum(nil)
}

func TestUpdateCommandChannels(t *testing.T) {
	target, _ := loadCommandFixtures(t)
	cases := []struct {
		name        string
		version     string
		args        []string
		want        string
		install     bool
		wrongSigner bool
		managed     bool
		// withdrawn drops the running nightly-ffffffff from the list and keeps
		// an older nightly in its place; newerRunning publishes it after commandNightly.
		withdrawn    bool
		newerRunning bool
		wantErr      bool
	}{
		{name: "stable follows stable on page two", version: "v0.48.0", want: "updated to v0.49.0", install: true},
		{name: "current stable never sees nightly", version: "v0.49.0", want: "already up to date"},
		{name: "nightly follows published date", version: "nightly-ffffffff", want: "updated to " + commandNightly, install: true},
		{name: "withdrawn newer nightly does not roll back", version: "nightly-ffffffff", withdrawn: true, want: "no longer includes nightly-ffffffff", wantErr: true},
		{name: "explicit recovery after withdrawal", version: "nightly-ffffffff", withdrawn: true, args: []string{"--channel", "nightly"}, want: "which can be older.\nupdating to " + commandNightly, install: true},
		{name: "explicit recovery json keeps stdout to the record", version: "nightly-ffffffff", withdrawn: true, args: []string{"--channel", "nightly", "--json"}, want: "{\n  \"version\": \"" + commandNightly + "\"\n}\nthe release list no longer includes", install: true},
		{name: "listed newer running nightly stays", version: "nightly-ffffffff", newerRunning: true, want: "already up to date"},
		{name: "explicit channel never rolls back a listed nightly", version: "nightly-ffffffff", newerRunning: true, args: []string{"--channel", "nightly"}, want: "already up to date"},
		{name: "same nightly", version: commandNightly, want: "already up to date"},
		{name: "opt in", version: "v0.49.0", args: []string{"--channel", "nightly"}, want: "updated to " + commandNightly, install: true},
		{name: "return stable", version: commandNightly, args: []string{"--channel", "stable"}, want: "updated to v0.49.0", install: true},
		{name: "stable signer rejected for nightly", version: "v0.49.0", args: []string{"--channel", "nightly"}, want: "failed to verify certificate identity", wrongSigner: true},
		{name: "nightly signer rejected for stable", version: commandNightly, args: []string{"--channel", "stable"}, want: "failed to verify certificate identity", wrongSigner: true},
		{name: "package manager refusal", version: "v0.49.0", args: []string{"--channel", "nightly"}, want: "separate direct binary", managed: true},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			var pages, downloads, attestations atomic.Int32
			var base string
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/releases":
					pages.Add(1)
					if r.URL.Query().Get("page") == "1" {
						w.Header().Set("Link", "</releases?page=2>; rel=\"next\"")
						listedTag, listedAt := "nightly-ffffffff", "2026-11-01T00:00:00Z"
						if test.withdrawn {
							listedTag = "nightly-99999999"
						}
						if test.newerRunning {
							listedAt = "2026-12-05T00:00:00Z"
						}
						fmt.Fprintf(w, `[{"tag_name":%q,"prerelease":true,"author":{"login":"github-actions[bot]"},"html_url":"https://github.com/wainmann/agent-manager/releases/tag/%s","published_at":%q},{"tag_name":"nightly-eeeeeeee","prerelease":true,"author":{"login":"somebody"},"html_url":"https://github.com/wainmann/agent-manager/releases/tag/nightly-eeeeeeee","published_at":"2026-12-03T00:00:00Z"},{"tag_name":"nightly-dddddddd","prerelease":true,"draft":true,"author":{"login":"github-actions[bot]"},"html_url":"https://github.com/wainmann/agent-manager/releases/tag/nightly-dddddddd","published_at":"2026-12-04T00:00:00Z"}]`, listedTag, listedTag, listedAt)
					} else {
						fmt.Fprintf(w, `[{"tag_name":%q,"prerelease":true,"author":{"login":"github-actions[bot]"},"html_url":"https://github.com/wainmann/agent-manager/releases/tag/%s","published_at":"2026-12-02T00:00:00Z"},{"tag_name":"v0.49.0","html_url":"https://github.com/wainmann/agent-manager/releases/tag/v0.49.0"}]`, commandNightly, commandNightly)
					}
				case "/attestations/sha256:" + fmt.Sprintf("%x", sha256.Sum256(target.Archive)):
					attestations.Add(1)
					bundle, wrongBundle := target.Stable, target.StableWrongSigner
					if update.IsNightly(test.version) && len(test.args) == 0 || len(test.args) > 0 && test.args[1] == "nightly" {
						bundle, wrongBundle = target.Nightly, target.NightlyWrongSigner
					}
					if test.wrongSigner {
						bundle = wrongBundle
					}
					fmt.Fprintf(w, `{"attestations":[{"bundle":%s,"initiator":"actions"}]}`, bundle)
				default:
					if !strings.HasPrefix(r.URL.Path, "/download/") {
						http.NotFound(w, r)
						return
					}
					downloads.Add(1)
					if strings.HasSuffix(r.URL.Path, "checksums.txt") {
						tag := strings.Split(r.URL.Path, "/")[2]
						ext := ".tar.gz"
						if runtime.GOOS == "windows" {
							ext = ".zip"
						}
						fmt.Fprintf(w, "%x  agent-manager_%s_%s_%s%s\n", sha256.Sum256(target.Archive), strings.TrimPrefix(tag, "v"), runtime.GOOS, runtime.GOARCH, ext)
					} else {
						w.Write(target.Archive)
					}
				}
			}))
			defer server.Close()
			base = server.URL
			executable := copyUpdateCommand(t, test.managed)
			wantDigest := sha256.Sum256([]byte("verified update fixture\n"))
			expected := wantDigest[:]
			if !test.install {
				expected = updateCommandDigest(t, executable)
			}
			output, err := runUpdateCommand(t, executable, base, test.version, t.TempDir(), test.args...)
			wantErr := test.wrongSigner || test.managed || test.wantErr
			if (err != nil) != wantErr || !strings.Contains(output, test.want) {
				t.Fatalf("update output %q, error %v, want %q (error %v)", output, err, test.want, wantErr)
			}
			if got := updateCommandDigest(t, executable); !bytes.Equal(got, expected) {
				t.Fatalf("installed binary digest = %x, want %x", got, expected)
			}
			if test.managed {
				if pages.Load() != 0 || downloads.Load() != 0 {
					t.Fatal("managed opt-in reached the network")
				}
				return
			}
			if pages.Load() != 2 {
				t.Fatalf("release pages = %d, want 2", pages.Load())
			}
			if test.install || test.wrongSigner {
				if downloads.Load() != 2 || attestations.Load() != 1 {
					t.Fatalf("downloads %d, attestations %d", downloads.Load(), attestations.Load())
				}
			} else if downloads.Load() != 0 {
				t.Fatal("up-to-date command downloaded an archive")
			}
		})
	}
}

func TestUpdateCommandNotModified(t *testing.T) {
	var pages, conditional atomic.Int32
	var base string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		pages.Add(1)
		etag := `"page-` + r.URL.Query().Get("page") + `"`
		if r.URL.Query().Get("page") == "1" {
			w.Header().Set("Link", "</releases?page=2>; rel=\"next\"")
		}
		if r.Header.Get("If-None-Match") == etag {
			conditional.Add(1)
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Header().Set("ETag", etag)
		if r.URL.Query().Get("page") == "1" {
			fmt.Fprint(w, `[]`)
			return
		}
		fmt.Fprint(w, `[{"tag_name":"v0.49.0","html_url":"https://github.com/wainmann/agent-manager/releases/tag/v0.49.0"}]`)
	}))
	defer server.Close()
	base = server.URL
	executable, configDir := copyUpdateCommand(t, false), t.TempDir()
	originalDigest := updateCommandDigest(t, executable)
	for range 2 {
		output, err := runUpdateCommand(t, executable, base, "v0.49.0", configDir)
		if err != nil || !strings.Contains(output, "already up to date") {
			t.Fatalf("update %q, %v", output, err)
		}
	}
	if got := updateCommandDigest(t, executable); !bytes.Equal(got, originalDigest) {
		t.Fatalf("up-to-date binary changed from %x to %x", originalDigest, got)
	}
	if pages.Load() != 4 || conditional.Load() != 2 {
		t.Fatalf("requests %d, conditional %d", pages.Load(), conditional.Load())
	}
}
