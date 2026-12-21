package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const appViewPath = "com.lumenlan.kite/ui/main.html"

func TestCheckAppsGuardsViews(t *testing.T) {
	view, err := os.ReadFile("testdata/peeknote-main.html")
	if err != nil {
		t.Fatal(err)
	}
	pluginJSON, err := os.ReadFile("testdata/peeknote-plugin.json")
	if err != nil {
		t.Fatal(err)
	}
	mcpJSON, err := os.ReadFile("testdata/peeknote-mcp.json")
	if err != nil {
		t.Fatal(err)
	}
	withoutMarker := bytes.Replace(view, []byte(` data-kite-ui="0.51.0"`), nil, 1)
	external := bytes.Replace(view, []byte("</body>"), []byte(`<script src="https://evil.example/x.js"></script></body>`), 1)
	changed := append(bytes.Clone(view), '\n')
	kiteUses := bytes.Replace(pluginJSON, []byte(`"uses": ["self:*"]`), []byte(`"uses": ["kite:kite_list_plugins"]`), 1)
	if bytes.Equal(kiteUses, pluginJSON) || bytes.Equal(withoutMarker, view) || bytes.Equal(external, view) {
		t.Fatal("a fixture edit did not apply")
	}
	for _, tc := range []struct {
		name      string
		source    string
		manifest  []byte
		views     [][]byte
		wantError string
	}{
		{name: "official app", source: "official", manifest: pluginJSON, views: [][]byte{view, view}},
		{name: "official app without the marker", source: "official", manifest: pluginJSON, views: [][]byte{withoutMarker}},
		{name: "bundled app", source: "builtin", manifest: pluginJSON, views: [][]byte{view}},
		{name: "bundled app without the marker", source: "builtin", manifest: pluginJSON, views: [][]byte{withoutMarker},
			wantError: "must carry data-kite-ui"},
		{name: "external script", source: "official", manifest: pluginJSON, views: [][]byte{external}, wantError: "app view main"},
		{name: "views differ by one byte", source: "official", manifest: pluginJSON, views: [][]byte{view, changed},
			wantError: "differs across platforms"},
		{name: "core tools in an official app", source: "official", manifest: kiteUses, views: [][]byte{view},
			wantError: "only for bundled apps"},
		{name: "core tools in a bundled app", source: "builtin", manifest: kiteUses, views: [][]byte{view}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root, _ := fixture(t)
			packages := make(map[string][]byte)
			var artifacts []artifact
			for i, shown := range tc.views {
				body := fixtureZIP(t, map[string][]byte{"plugin.json": tc.manifest, "mcp.json": mcpJSON, appViewPath: shown})
				name := fmt.Sprintf("peeknote-%d.zip", i)
				artifacts = append(artifacts, artifact{
					Platform: fmt.Sprintf("platform-%d", i),
					URL:      "https://plugins.lumenlan.com/v1/packages/peeknote/1.0.0/" + name,
					SHA256:   fmt.Sprintf("%x", sha256.Sum256(body)),
				})
				packages["/lumenlanai/kite-plugin-peeknote/releases/download/v1.0.0/"+name] = body
			}
			writeRelease(t, root, "peeknote", "1.0.0", tc.source, tc.manifest, artifacts)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				body, ok := packages[req.URL.Path]
				if !ok {
					t.Errorf("unexpected package request: %s", req.URL.Path)
					http.NotFound(w, req)
					return
				}
				w.Write(body)
			}))
			defer server.Close()
			releases, err := addedReleases(root, "")
			if err != nil {
				t.Fatal(err)
			}
			err = newPackageFetcher(server.URL).checkApps(releases)
			if tc.wantError == "" && err != nil ||
				tc.wantError != "" && (err == nil || !strings.Contains(err.Error(), tc.wantError)) {
				t.Fatalf("check-apps error = %v, want %q", err, tc.wantError)
			}
		})
	}
	// A release without an app is never downloaded.
	root, _ := fixture(t)
	addRelease(t, root, "1.0.0")
	releases, err := addedReleases(root, "")
	if err != nil {
		t.Fatal(err)
	}
	failing := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		t.Errorf("unexpected package request: %s", req.URL.Path)
	}))
	defer failing.Close()
	if err := newPackageFetcher(failing.URL).checkApps(releases); err != nil {
		t.Fatal(err)
	}
}

func TestFetchCoreRegistersBundledOps(t *testing.T) {
	view, err := os.ReadFile("testdata/peeknote-main.html")
	if err != nil {
		t.Fatal(err)
	}
	opsManifest, err := os.ReadFile("testdata/ops-plugin.json")
	if err != nil {
		t.Fatal(err)
	}
	opsMCP := []byte(`{"$schema":"https://agent-plugins.org/schemas/1.0.0/mcp.schema.json","mcpServers":{}}`)
	body := fixtureZIP(t, map[string][]byte{"plugin.json": opsManifest, "mcp.json": opsMCP, appViewPath: view})
	published := func(sum [32]byte, name string) []byte {
		return fmt.Appendf(nil, `{"name":%q,"version":"1.0.0","protocol":"1.1","minCore":"0.51.0","source":"official",
			"manifestSha256":"%x","artifacts":[{"platform":"any","url":"https://plugins.lumenlan.com/v1/packages/%s/1.0.0/ops-1.0.0.zip","sha256":"%x"}]}`,
			name, sha256.Sum256(opsManifest), name, sum)
	}
	const base = "/lumenlanai/kite/releases/download/v0.51.0/"
	serve := func(release []byte) *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			switch req.URL.Path {
			case base + "ops-release.json":
				w.Write(release)
			case base + "ops-1.0.0.zip":
				w.Write(body)
			default:
				http.NotFound(w, req)
			}
		}))
	}

	root, _ := fixture(t)
	server := serve(published(sha256.Sum256(body), "ops"))
	defer server.Close()
	fetcher := newPackageFetcher(server.URL)
	for range 2 { // fetching the same release again changes nothing
		if err := fetcher.fetchCore(root, "v0.51.0"); err != nil {
			t.Fatal(err)
		}
	}
	releases, builtins, err := loadSources(root)
	if err != nil || len(releases) != 1 || len(builtins) != 0 {
		t.Fatalf("sources = %v %v %v", releases, builtins, err)
	}
	ops := releases[0]
	var fields map[string]any
	if err := json.Unmarshal(ops.JSON, &fields); err != nil {
		t.Fatal(err)
	}
	if ops.Source != "builtin" || ops.Origin != "core-release" || ops.CoreTag != "v0.51.0" || !bytes.Equal(ops.Manifest, opsManifest) ||
		fields["minCore"] != "0.51.0" || ops.Identity != (reservedName{Name: "ops", ToolPrefix: "ops"}) {
		t.Fatalf("unexpected ops entry: %s", ops.JSON)
	}
	// The package is fetched from the core release and passes the bundled-app checks.
	if err := fetcher.checkApps(releases); err != nil {
		t.Fatal(err)
	}
	if _, err := fetcher.fetchPackage(ops, ops.Artifacts[0]); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "releases", "ops", "1.0.0", "plugin.json"), append(opsManifest, '\n'), 0644); err != nil {
		t.Fatal(err)
	}
	if err := fetcher.fetchCore(root, "v0.51.0"); err == nil || !strings.Contains(err.Error(), "immutable") {
		t.Fatalf("fetch-core over a changed entry = %v, want an immutability error", err)
	}

	for _, tc := range []struct{ name, tag, release, wantError string }{
		{name: "digest mismatch", tag: "v0.51.0", release: string(published(sha256.Sum256(nil), "ops")), wantError: "sha256 does not match"},
		{name: "another plugin", tag: "v0.51.0", release: string(published(sha256.Sum256(body), "quill")), wantError: "must describe the ops package"},
		{name: "not a release tag", tag: "main", release: string(published(sha256.Sum256(body), "ops")), wantError: "invalid core release tag"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bad := serve([]byte(tc.release))
			defer bad.Close()
			root, _ := fixture(t)
			err := newPackageFetcher(bad.URL).fetchCore(root, tc.tag)
			if err == nil || !strings.Contains(err.Error(), tc.wantError) {
				t.Fatalf("fetch-core error = %v, want %q", err, tc.wantError)
			}
			if _, err := os.Stat(filepath.Join(root, "releases", "ops")); err == nil {
				t.Fatal("a rejected package left an entry behind")
			}
		})
	}
}

func writeRelease(t *testing.T, root, name, version, source string, manifest []byte, artifacts []artifact) {
	t.Helper()
	dir := filepath.Join(root, "releases", name, version)
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	writeFixture(t, filepath.Join(dir, "plugin.json"), manifest)
	data, err := json.Marshal(artifacts)
	if err != nil {
		t.Fatal(err)
	}
	writeFixture(t, filepath.Join(dir, "release.json"), fmt.Appendf(nil,
		`{"name":%q,"version":%q,"protocol":"1.1","source":%q,"manifestSha256":"%x","artifacts":%s}`,
		name, version, source, sha256.Sum256(manifest), data))
}
