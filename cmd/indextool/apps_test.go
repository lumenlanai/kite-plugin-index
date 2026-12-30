package main

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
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
	opsManifest, err := os.ReadFile("testdata/ops-plugin.json")
	if err != nil {
		t.Fatal(err)
	}
	opsMCP := []byte(`{"$schema":"https://agent-plugins.org/schemas/1.0.0/mcp.schema.json","mcpServers":{}}`)
	noApp := []byte(`{"name":"peeknote","version":"1.0.0","extensions":{"com.lumenlan.kite":{"protocol":"1.1","toolPrefix":"peeknote"}}}`)
	withoutMarker := bytes.Replace(view, []byte(` data-kite-ui="0.51.0"`), nil, 1)
	external := bytes.Replace(view, []byte("</body>"), []byte(`<script src="https://evil.example/x.js"></script></body>`), 1)
	changed := append(bytes.Clone(view), '\n')
	kiteUses := bytes.Replace(pluginJSON, []byte(`"uses": ["self:*"]`), []byte(`"uses": ["kite:kite_list_plugins"]`), 1)
	protocol12 := bytes.Replace(pluginJSON, []byte(`"protocol": "1.1"`), []byte(`"protocol": "1.2"`), 1)
	if bytes.Equal(protocol12, pluginJSON) || bytes.Equal(kiteUses, pluginJSON) || bytes.Equal(withoutMarker, view) || bytes.Equal(external, view) {
		t.Fatal("a fixture edit did not apply")
	}
	// An app that only uses the tools of the plugins it depends on has none of its own.
	composed := []byte(`{"$schema":"https://agent-plugins.org/schemas/1.0.0/plugin.schema.json","name":"peeknote","version":"1.0.0",
		"extensions":{"com.lumenlan.kite":{"protocol":"1.3","toolPrefix":"peeknote","category":"product",
		"displayName":{"zh":"速记","en":"Peeknote"},
		"description":{"zh":"整理笔记","en":"Sort notes"},
		"dependencies":[{"plugin":"quill","minVersion":"1.0.0","tools":["list_notes"],"purpose":{"zh":"读取笔记","en":"Read notes"}}],
		"app":{"views":[{"name":"main","file":"com.lumenlan.kite/ui/main.html","title":{"zh":"速记","en":"Peeknote"}}],"entry":"main","uses":[]}}}}`)
	independent := bytes.Replace(composed, []byte(`"dependencies":[{"plugin":"quill","minVersion":"1.0.0","tools":["list_notes"],"purpose":{"zh":"读取笔记","en":"Read notes"}}],`), nil, 1)
	if bytes.Equal(independent, composed) {
		t.Fatal("a fixture edit did not apply")
	}
	// A protocol 1.4 app may get the tools it needs from its permissions.
	permissionUses := []byte(`{"$schema":"https://agent-plugins.org/schemas/1.0.0/plugin.schema.json","name":"peeknote","version":"1.0.0",
		"extensions":{"com.lumenlan.kite":{"protocol":"1.4","toolPrefix":"peeknote","category":"product",
		"displayName":{"zh":"速记","en":"Peeknote"},
		"description":{"zh":"整理笔记","en":"Sort notes"},
		"app":{"views":[{"name":"main","file":"com.lumenlan.kite/ui/main.html","title":{"zh":"速记","en":"Peeknote"}}],"entry":"main","uses":[],"permissions":["ops_view","ops_act"]}}}}`)
	for _, tc := range []struct {
		name       string
		source     string
		bundled    bool   // the ops package taken from a core release
		manifest   []byte // registered in releases/; the package carries the same bytes unless packaged is set
		packaged   []byte
		views      [][]byte
		duplicated string // an entry written twice into every package
		wantError  string
	}{
		{name: "official app", source: "official", manifest: pluginJSON, views: [][]byte{view, view}},
		{name: "official app on protocol 1.2", source: "official", manifest: protocol12, views: [][]byte{view}},
		{name: "official app on protocol 1.4 with permissions", source: "official", manifest: permissionUses, views: [][]byte{view}},
		{name: "official app without the marker", source: "official", manifest: pluginJSON, views: [][]byte{withoutMarker}},
		{name: "app that only uses its dependencies", source: "official", manifest: composed, views: [][]byte{view}},
		{name: "app with no tools and no dependencies", source: "official", manifest: independent, views: [][]byte{view},
			wantError: "app.uses"},
		{name: "release without an app", source: "official", manifest: noApp, views: [][]byte{view}},
		{name: "bundled ops app", source: "builtin", bundled: true, manifest: opsManifest, views: [][]byte{view}},
		{name: "bundled ops app without the marker", source: "builtin", bundled: true, manifest: opsManifest, views: [][]byte{withoutMarker},
			wantError: "must carry data-kite-ui"},
		{name: "plugin repository claims a bundled app", source: "builtin", manifest: pluginJSON, views: [][]byte{view},
			wantError: "bundled app must be a listed package"},
		{name: "plugin repository claims bundled core tools", source: "builtin", manifest: kiteUses, views: [][]byte{view},
			wantError: "bundled app must be a listed package"},
		{name: "core tools in an official app", source: "official", manifest: kiteUses, views: [][]byte{view},
			wantError: "only for bundled apps"},
		{name: "external script", source: "official", manifest: pluginJSON, views: [][]byte{external}, wantError: "app view main"},
		{name: "views differ by one byte", source: "official", manifest: pluginJSON, views: [][]byte{view, changed},
			wantError: "differs across platforms"},
		{name: "package has an app the registered manifest lacks", source: "official", manifest: noApp, packaged: pluginJSON,
			views: [][]byte{view}, wantError: "differs from the registered manifest"},
		{name: "view entry appears twice", source: "official", manifest: pluginJSON, views: [][]byte{view},
			duplicated: appViewPath, wantError: "more than one " + appViewPath},
		{name: "plugin.json entry appears twice", source: "official", manifest: pluginJSON, views: [][]byte{view},
			duplicated: "plugin.json", wantError: "more than one plugin.json"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root, _ := fixture(t)
			name, directory, mcp, extra := "peeknote", "/lumenlanai/kite-plugin-peeknote/releases/download/v1.0.0/", mcpJSON, ""
			if tc.bundled {
				name, directory, mcp = "ops", "/lumenlanai/kite/releases/download/v0.51.0/", opsMCP
				extra = `,"origin":"core-release","coreTag":"v0.51.0"`
			}
			if bytes.Equal(tc.manifest, composed) || bytes.Equal(tc.manifest, independent) || bytes.Equal(tc.manifest, permissionUses) {
				mcp = opsMCP // no servers of its own
			}
			packaged := tc.manifest
			if tc.packaged != nil {
				packaged = tc.packaged
			}
			packages := make(map[string][]byte)
			var artifacts []artifact
			for i, shown := range tc.views {
				entries := map[string][]byte{"plugin.json": packaged, "mcp.json": mcp, appViewPath: shown}
				if needsGuide(tc.manifest) {
					entries["skills/"+name+"/SKILL.md"] = []byte("guide")
				}
				body := duplicateZIP(t, entries, tc.duplicated, []byte("other bytes"))
				file := fmt.Sprintf("%s-%d.zip", name, i)
				artifacts = append(artifacts, artifact{
					Platform: fmt.Sprintf("platform-%d", i),
					URL:      "https://plugins.lumenlan.com/v1/packages/" + name + "/1.0.0/" + file,
					SHA256:   fmt.Sprintf("%x", sha256.Sum256(body)),
				})
				packages[directory+file] = body
			}
			writeRelease(t, root, name, "1.0.0", tc.source, extra, tc.manifest, artifacts)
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
			if err == nil {
				err = newPackageFetcher(server.URL).checkPackages(releases, true)
			}
			if tc.wantError == "" && err != nil ||
				tc.wantError != "" && (err == nil || !strings.Contains(err.Error(), tc.wantError)) {
				t.Fatalf("check-packages error = %v, want %q", err, tc.wantError)
			}
		})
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
	twice := duplicateZIP(t, map[string][]byte{"plugin.json": opsManifest, "mcp.json": opsMCP, appViewPath: view}, "plugin.json", []byte("{}"))
	published := func(pkg []byte, name string) []byte {
		return fmt.Appendf(nil, `{"name":%q,"version":"1.0.0","protocol":"1.1","minCore":"0.51.0","source":"official",
			"manifestSha256":"%x","artifacts":[{"platform":"any","url":"https://plugins.lumenlan.com/v1/packages/%s/1.0.0/ops-1.0.0.zip","sha256":"%x"}]}`,
			name, sha256.Sum256(opsManifest), name, sha256.Sum256(pkg))
	}
	listing := func(tag string, draft, prerelease bool, assets ...string) []byte {
		info := map[string]any{"tag_name": tag, "draft": draft, "prerelease": prerelease}
		var listed []map[string]string
		for _, name := range assets {
			listed = append(listed, map[string]string{"name": name})
		}
		info["assets"] = listed
		data, err := json.Marshal(info)
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	const base = "/lumenlanai/kite/releases/download/v0.51.0/"
	all := []string{"ops-release.json", "ops-1.0.0.zip"}
	serve := func(info, release, pkg []byte) *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			switch req.URL.Path {
			case "/repos/lumenlanai/kite/releases/tags/v0.51.0":
				w.Write(info)
			case base + "ops-release.json":
				w.Write(release)
			case base + "ops-1.0.0.zip":
				w.Write(pkg)
			default:
				http.NotFound(w, req)
			}
		}))
	}

	root, _ := fixture(t)
	// A pre-release is accepted: ops is signed into the directory before the core release turns official.
	server := serve(listing("v0.51.0", false, true, all...), published(body, "ops"), body)
	defer server.Close()
	fetcher := newPackageFetcher(server.URL)
	for range 2 { // fetching the same release again changes nothing
		if err := fetcher.fetchCore(root); err != nil {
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
	if err := fetcher.checkPackages(releases, true); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "releases", "ops", "1.0.0", "plugin.json"), append(opsManifest, '\n'), 0644); err != nil {
		t.Fatal(err)
	}
	if err := fetcher.fetchCore(root); err == nil || !strings.Contains(err.Error(), "immutable") {
		t.Fatalf("fetch-core over a changed entry = %v, want an immutability error", err)
	}

	for _, tc := range []struct {
		name, wantError    string
		info, release, pkg []byte
		apps               string // core-apps.json, when not the fixture's
	}{
		{name: "digest mismatch", info: listing("v0.51.0", false, false, all...),
			release: published(nil, "ops"), pkg: body, wantError: "sha256 does not match"},
		{name: "another plugin", info: listing("v0.51.0", false, false, all...),
			release: published(body, "quill"), pkg: body, wantError: "must describe the ops package"},
		{name: "a second listed app the release lacks", info: listing("v0.51.0", false, false, all...),
			release: published(body, "ops"), pkg: body, wantError: "does not list delivery-release.json",
			apps: `[{"name":"ops","coreTag":"v0.51.0"},{"name":"delivery","coreTag":"v0.51.0"}]`},
		{name: "not a release tag", apps: `[{"name":"ops","coreTag":"main"}]`, wantError: "invalid core release tag"},
		{name: "release candidate with rc zero", apps: `[{"name":"ops","coreTag":"v0.51.0-rc0"}]`, wantError: "invalid core release tag"},
		{name: "no tag", apps: `[{"name":"ops"}]`, wantError: "invalid core release tag"},
		{name: "app listed twice for the same tag", apps: `[{"name":"ops","coreTag":"v0.51.0"},{"name":"ops","coreTag":"v0.51.0"}]`,
			wantError: "duplicate entry"},
		{name: "draft release", info: listing("v0.51.0", true, false, all...),
			release: published(body, "ops"), pkg: body, wantError: "not a published release"},
		{name: "another tag in the metadata", info: listing("v0.50.0", false, false, all...),
			release: published(body, "ops"), pkg: body, wantError: "not a published release"},
		{name: "package not listed by the release", info: listing("v0.51.0", false, false, "ops-release.json"),
			release: published(body, "ops"), pkg: body, wantError: "does not list"},
		{name: "plugin.json entry appears twice", info: listing("v0.51.0", false, false, all...),
			release: published(twice, "ops"), pkg: twice, wantError: "more than one plugin.json"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bad := serve(tc.info, tc.release, tc.pkg)
			defer bad.Close()
			root, _ := fixture(t)
			if tc.apps != "" {
				writeFixture(t, filepath.Join(root, "core-apps.json"), []byte(tc.apps))
			}
			err := newPackageFetcher(bad.URL).fetchCore(root)
			if err == nil || !strings.Contains(err.Error(), tc.wantError) {
				t.Fatalf("fetch-core error = %v, want %q", err, tc.wantError)
			}
			if _, err := os.Stat(filepath.Join(root, "releases", "ops")); err == nil {
				t.Fatal("a rejected package left an entry behind")
			}
		})
	}
}

// Each app comes from the release it names, and moving a published app to a release that rebuilt it
// under the same version is refused.
func TestFetchCoreTakesEachAppFromItsOwnRelease(t *testing.T) {
	opsManifest, err := os.ReadFile("testdata/ops-plugin.json")
	if err != nil {
		t.Fatal(err)
	}
	deliveryManifest := []byte(`{"name":"delivery","version":"1.0.0","extensions":{"com.lumenlan.kite":{"protocol":"1.1","toolPrefix":"delivery"}}}`)
	assets := make(map[string][]byte) // path on the server to body
	release := func(tag, name string, manifest []byte, build string) {
		pkg := fixtureZIP(t, map[string][]byte{"plugin.json": manifest, "build": []byte(build)})
		base := "/lumenlanai/kite/releases/download/" + tag + "/"
		assets[base+name+"-release.json"] = fmt.Appendf(nil, `{"name":%q,"version":"1.0.0","protocol":"1.1","source":"official",
			"manifestSha256":"%x","artifacts":[{"platform":"any","url":"https://plugins.lumenlan.com/v1/packages/%s/1.0.0/%s-1.0.0.zip","sha256":"%x"}]}`,
			name, sha256.Sum256(manifest), name, name, sha256.Sum256(pkg))
		assets[base+name+"-1.0.0.zip"] = pkg
		assets["/repos/lumenlanai/kite/releases/tags/"+tag] = fmt.Appendf(assets["/repos/lumenlanai/kite/releases/tags/"+tag],
			"%s-release.json %s-1.0.0.zip ", name, name)
	}
	release("v0.51.0", "ops", opsManifest, "first")
	release("v0.53.0", "ops", opsManifest, "rebuilt")
	release("v0.53.0", "delivery", deliveryManifest, "first")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		body, ok := assets[req.URL.Path]
		if !ok {
			http.NotFound(w, req)
			return
		}
		if tag, isListing := strings.CutPrefix(req.URL.Path, "/repos/lumenlanai/kite/releases/tags/"); isListing {
			var listed []coreAsset
			for _, name := range strings.Fields(string(body)) {
				listed = append(listed, coreAsset{Name: name})
			}
			json.NewEncoder(w).Encode(coreReleaseInfo{TagName: tag, Assets: listed})
			return
		}
		w.Write(body)
	}))
	defer server.Close()
	fetch := func(apps string) string {
		t.Helper()
		root, _ := fixture(t)
		writeFixture(t, filepath.Join(root, "core-apps.json"), []byte(apps))
		if err := newPackageFetcher(server.URL).fetchCore(root); err != nil {
			t.Fatal(err)
		}
		return root
	}

	root := fetch(`[{"name":"delivery","coreTag":"v0.53.0"},{"name":"ops","coreTag":"v0.51.0"}]`)
	releases, _, err := loadSources(root)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, r := range releases {
		got = append(got, r.Name+"@"+r.CoreTag)
	}
	if want := []string{"delivery@v0.53.0", "ops@v0.51.0"}; !slices.Equal(got, want) {
		t.Fatalf("releases = %v, want %v", got, want)
	}
	index, err := buildIndex(root, "", "", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	previous := filepath.Join(t.TempDir(), "index.json")
	if err := writeJSON(previous, index); err != nil {
		t.Fatal(err)
	}
	if err := checkImmutable(root, previous); err != nil {
		t.Fatal(err)
	}

	moved := fetch(`[{"name":"delivery","coreTag":"v0.53.0"},{"name":"ops","coreTag":"v0.53.0"}]`)
	err = checkImmutable(moved, previous)
	if err == nil || !strings.Contains(err.Error(), "ops/1.0.0: artifacts[0].sha256, coreTag") || strings.Contains(err.Error(), "delivery") {
		t.Fatalf("check-immutable over a moved app = %v, want ops refused", err)
	}
}

// duplicateZIP writes the entries and, when name is not empty, a second entry under that name.
func duplicateZIP(t *testing.T, entries map[string][]byte, name string, other []byte) []byte {
	t.Helper()
	var out bytes.Buffer
	archive := zip.NewWriter(&out)
	add := func(entry string, data []byte) {
		file, err := archive.Create(entry)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := file.Write(data); err != nil {
			t.Fatal(err)
		}
	}
	for entry, data := range entries {
		add(entry, data)
	}
	if name != "" {
		add(name, other)
	}
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func writeRelease(t *testing.T, root, name, version, source, extra string, manifest []byte, artifacts []artifact) {
	t.Helper()
	protocol, err := readManifestProtocol(manifest)
	if err != nil {
		t.Fatal(err)
	}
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
		`{"name":%q,"version":%q,"protocol":%q,"source":%q%s,"manifestSha256":"%x","artifacts":%s}`,
		name, version, protocol, source, extra, sha256.Sum256(manifest), data))
}
