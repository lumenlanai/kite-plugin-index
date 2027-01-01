package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/lumenlanai/kite/pluginsdk/manifest"
)

const protocol15FixtureDir = "testdata/protocol-1.5"

const plainFileHandlerManifest = `{
  "$schema": "https://agent-plugins.org/schemas/1.0.0/plugin.schema.json",
  "name": "plainview",
  "version": "1.0.0",
  "description": "Preview plain text files without tools",
  "extensions": {
    "com.lumenlan.kite": {
      "protocol": "1.5",
      "toolPrefix": "plainview",
      "displayName": {"zh": "纯文本预览", "en": "Plain View"},
      "description": {"zh": "只处理文本文件的应用", "en": "App with file handlers only"},
      "category": "product",
      "hosts": [],
      "tools": {},
      "app": {
        "entry": "main",
        "uses": [],
        "views": [
          {"name": "main", "file": "com.lumenlan.kite/ui/main.html", "title": {"zh": "纯文本预览", "en": "Plain View"}}
        ],
        "fileHandlers": [
          {"view": "main", "extensions": [".txt", ".md"], "maxBytes": 1024}
        ]
      }
    }
  }
}`

const emptyMCPJSON = `{"$schema":"https://agent-plugins.org/schemas/1.0.0/mcp.schema.json","mcpServers":{}}`

type newCoreRelease struct {
	Name           string     `json:"name"`
	Version        string     `json:"version"`
	Protocol       string     `json:"protocol"`
	MinCore        string     `json:"minCore,omitempty"`
	Source         string     `json:"source"`
	ManifestSHA256 string     `json:"manifestSha256"`
	Artifacts      []artifact `json:"artifacts"`
	App            *bool      `json:"app"`
	FileExtensions []string   `json:"fileExtensions"`
	NotifyEvents   []string   `json:"notifyEvents"`
}

func mutateManifest(t *testing.T, data []byte, mutate func(kite map[string]any)) []byte {
	t.Helper()
	var doc map[string]any
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatal(err)
	}
	extensions, ok := doc["extensions"].(map[string]any)
	if !ok {
		t.Fatal("manifest has no extensions object")
	}
	kite, ok := extensions["com.lumenlan.kite"].(map[string]any)
	if !ok {
		t.Fatal("manifest has no com.lumenlan.kite extension")
	}
	mutate(kite)
	out, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func appendReleaseFields(t *testing.T, release []byte, extra string) []byte {
	t.Helper()
	trimmed := strings.TrimSpace(string(release))
	if !strings.HasSuffix(trimmed, "}") {
		t.Fatal("release JSON has no closing brace")
	}
	out := []byte(strings.TrimSuffix(trimmed, "}") + "," + extra + "}")
	if !json.Valid(out) {
		t.Fatalf("extra release fields produce invalid JSON: %s", out)
	}
	return out
}

func releaseWithProtocol(t *testing.T, release []byte, protocolLiteral string) []byte {
	t.Helper()
	if protocolLiteral == "" {
		out := bytes.Replace(release, []byte(`"protocol":"1.5",`), nil, 1)
		if bytes.Equal(out, release) {
			t.Fatal("release protocol removal did not apply")
		}
		return out
	}
	out := bytes.Replace(release, []byte(`"protocol":"1.5"`), []byte(`"protocol":`+protocolLiteral), 1)
	if bytes.Equal(out, release) && protocolLiteral != `"1.5"` {
		t.Fatal("release protocol replacement did not apply")
	}
	return out
}

func protocol15Fixture(t *testing.T, name, kind string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(protocol15FixtureDir, name+"."+kind+".json"))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func protocol15ViewFiles(t *testing.T, manifestJSON []byte) []string {
	t.Helper()
	var plugin struct {
		Extensions struct {
			Kite struct {
				App struct {
					Views []struct {
						File string `json:"file"`
					} `json:"views"`
				} `json:"app"`
			} `json:"com.lumenlan.kite"`
		} `json:"extensions"`
	}
	if err := json.Unmarshal(manifestJSON, &plugin); err != nil {
		t.Fatal(err)
	}
	files := make([]string, 0, len(plugin.Extensions.Kite.App.Views))
	for _, view := range plugin.Extensions.Kite.App.Views {
		files = append(files, view.File)
	}
	return files
}

func protocol15Package(t *testing.T, name string, manifest, mcp, view []byte) []byte {
	t.Helper()
	entries := map[string][]byte{"plugin.json": manifest, "mcp.json": mcp}
	for _, file := range protocol15ViewFiles(t, manifest) {
		entries[file] = view
	}
	if needsGuide(manifest) {
		entries["skills/"+name+"/SKILL.md"] = []byte("# Guide\n")
	}
	return fixtureZIP(t, entries)
}

func protocol15ReleaseJSON(t *testing.T, name, source, origin, coreTag string, manifest, pkg []byte, extra string) []byte {
	t.Helper()
	filename := name + "-1.0.0-any.zip"
	artifacts := []artifact{{
		Platform: "any",
		URL:      "https://plugins.lumenlan.com/v1/packages/" + name + "/1.0.0/" + filename,
		SHA256:   fmt.Sprintf("%x", sha256.Sum256(pkg)),
	}}
	artifactJSON, err := json.Marshal(artifacts)
	if err != nil {
		t.Fatal(err)
	}
	originJSON := ""
	if origin != "" || coreTag != "" {
		originJSON = fmt.Sprintf(`,"origin":%q,"coreTag":%q`, origin, coreTag)
	}
	return fmt.Appendf(nil, `{"name":%q,"version":"1.0.0","protocol":"1.5","source":%q%s,"manifestSha256":"%x","artifacts":%s%s}`,
		name, source, originJSON, sha256.Sum256(manifest), artifactJSON, extra)
}

func protocol15PackagePath(name, version, source, coreTag, filename string) string {
	if source == "builtin" {
		return "/lumenlanai/kite/releases/download/" + coreTag + "/" + filename
	}
	return "/lumenlanai/kite-plugin-" + name + "/releases/download/v" + version + "/" + filename
}

func writeProtocol15Release(t *testing.T, root, name, source, origin, coreTag string, manifest, pkg []byte, extra string) []byte {
	t.Helper()
	dir := filepath.Join(root, "releases", name, "1.0.0")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	releaseJSON := protocol15ReleaseJSON(t, name, source, origin, coreTag, manifest, pkg, extra)
	writeFixture(t, filepath.Join(dir, "plugin.json"), manifest)
	writeFixture(t, filepath.Join(dir, "release.json"), releaseJSON)
	return releaseJSON
}

func TestProtocol15ReleasesFlow(t *testing.T) {
	view, err := os.ReadFile("testdata/peeknote-main.html")
	if err != nil {
		t.Fatal(err)
	}
	const notifyEventsJSON = `["authz_pending","delegation_done","delegation_failed","machine_offline"]`
	cases := []struct {
		name               string
		source             string
		origin             string
		coreTag            string
		manifest           []byte
		mcp                []byte
		extra              string
		wantApp            bool
		wantFileExtensions []string
		wantNotifyEvents   []string
	}{
		{
			name:               "office-preview",
			source:             "official",
			manifest:           protocol15Fixture(t, "office-preview", "plugin"),
			mcp:                protocol15Fixture(t, "office-preview", "mcp"),
			extra:              `,"app":true,"fileExtensions":[".docx",".pptx",".xlsx"]`,
			wantApp:            true,
			wantFileExtensions: []string{".docx", ".pptx", ".xlsx"},
		},
		{
			name:               "action-insights",
			source:             "builtin",
			origin:             originCoreRelease,
			coreTag:            "v0.55.0",
			manifest:           protocol15Fixture(t, "action-insights", "plugin"),
			mcp:                protocol15Fixture(t, "action-insights", "mcp"),
			extra:              `,"app":true`,
			wantApp:            true,
			wantFileExtensions: nil,
		},
		{
			name:               "plainview",
			source:             "official",
			manifest:           []byte(plainFileHandlerManifest),
			mcp:                []byte(emptyMCPJSON),
			extra:              `,"app":true,"fileExtensions":[".md",".txt"]`,
			wantApp:            true,
			wantFileExtensions: []string{".md", ".txt"},
		},
		{
			name:               "feishu",
			source:             "official",
			manifest:           protocol15Fixture(t, "feishu", "plugin"),
			mcp:                protocol15Fixture(t, "feishu", "mcp"),
			extra:              `,"app":false,"fileExtensions":[],"notifyEvents":` + notifyEventsJSON,
			wantApp:            false,
			wantFileExtensions: []string{},
			wantNotifyEvents:   []string{"authz_pending", "delegation_done", "delegation_failed", "machine_offline"},
		},
	}

	root, _ := fixture(t)
	writeFixture(t, filepath.Join(root, "core-apps.json"), []byte(`[{"name":"action-insights","coreTag":"v0.55.0"}]`))
	packages := make(map[string][]byte)
	for _, tc := range cases {
		pkg := protocol15Package(t, tc.name, tc.manifest, tc.mcp, view)
		writeProtocol15Release(t, root, tc.name, tc.source, tc.origin, tc.coreTag, tc.manifest, pkg, tc.extra)
		filename := tc.name + "-1.0.0-any.zip"
		packages[protocol15PackagePath(tc.name, "1.0.0", tc.source, tc.coreTag, filename)] = pkg
	}

	releases, builtins, err := loadSources(root)
	if err != nil {
		t.Fatalf("verify: %v", err)
	}
	if len(releases) != len(cases) || len(builtins) != 0 {
		t.Fatalf("sources = %d releases, %d builtins, want %d and 0", len(releases), len(builtins), len(cases))
	}
	for _, release := range releases {
		if release.Protocol != "1.5" {
			t.Fatalf("%s protocol = %q, want 1.5", release.releaseID, release.Protocol)
		}
	}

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
	fetcher := newPackageFetcher(server.URL)
	if err := fetcher.checkPackages(releases, true); err != nil {
		t.Fatalf("check-packages: %v", err)
	}

	index, err := buildIndex(root, "", "", time.Date(2026, time.December, 29, 0, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	if len(index.Plugins) != 0 {
		t.Fatalf("plugins holds %d releases, want only protocolReleases[\"1.5\"]", len(index.Plugins))
	}
	previous := filepath.Join(t.TempDir(), "previous.json")
	if err := writeJSON(previous, index); err != nil {
		t.Fatal(err)
	}
	if err := checkImmutable(root, previous); err != nil {
		t.Fatalf("check-immutable over 1.5 releases: %v", err)
	}
	listed := index.ProtocolReleases["1.5"]
	if len(listed) != len(cases) {
		t.Fatalf("protocolReleases[\"1.5\"] has %d releases, want %d", len(listed), len(cases))
	}
	listedByName := make(map[string]json.RawMessage, len(listed))
	for _, raw := range listed {
		var fields struct {
			Name string `json:"name"`
		}
		if err := json.Unmarshal(raw, &fields); err != nil {
			t.Fatal(err)
		}
		listedByName[fields.Name] = raw
	}
	for _, tc := range cases {
		raw, ok := listedByName[tc.name]
		if !ok {
			t.Fatalf("%s missing from protocolReleases[\"1.5\"]", tc.name)
		}
		var got struct {
			App            *bool    `json:"app"`
			FileExtensions []string `json:"fileExtensions"`
			NotifyEvents   []string `json:"notifyEvents"`
		}
		if err := json.Unmarshal(raw, &got); err != nil {
			t.Fatal(err)
		}
		if got.App == nil || *got.App != tc.wantApp {
			t.Errorf("%s app = %v, want %t", tc.name, got.App, tc.wantApp)
		}
		if !slices.Equal(got.FileExtensions, tc.wantFileExtensions) {
			t.Errorf("%s fileExtensions = %v, want %v", tc.name, got.FileExtensions, tc.wantFileExtensions)
		}
		if !slices.Equal(got.NotifyEvents, tc.wantNotifyEvents) {
			t.Errorf("%s notifyEvents = %v, want %v", tc.name, got.NotifyEvents, tc.wantNotifyEvents)
		}
	}

	var newCore struct {
		Plugins          []newCoreRelease            `json:"plugins"`
		ProtocolReleases map[string][]newCoreRelease `json:"protocolReleases"`
	}
	if err := json.Unmarshal(directoryBytes(t, index), &newCore); err != nil {
		t.Fatalf("new core Release decode failed: %v", err)
	}
	if len(newCore.Plugins) != 0 || len(newCore.ProtocolReleases["1.5"]) != len(cases) {
		t.Fatalf("new core decoded plugins=%d protocolReleases[1.5]=%d", len(newCore.Plugins), len(newCore.ProtocolReleases["1.5"]))
	}
	seenNewCore := make(map[string]bool)
	for _, release := range newCore.ProtocolReleases["1.5"] {
		seenNewCore[release.Name] = true
		for _, tc := range cases {
			if release.Name != tc.name {
				continue
			}
			if release.App == nil || *release.App != tc.wantApp ||
				!slices.Equal(release.FileExtensions, tc.wantFileExtensions) ||
				!slices.Equal(release.NotifyEvents, tc.wantNotifyEvents) {
				t.Errorf("new core decoded %s = app %v extensions %v notify %v", tc.name, release.App, release.FileExtensions, release.NotifyEvents)
			}
		}
	}
	for _, tc := range cases {
		if !seenNewCore[tc.name] {
			t.Errorf("new core decode is missing %s", tc.name)
		}
	}

	out := t.TempDir()
	if err := fetcher.stage(root, "", out); err != nil {
		t.Fatalf("stage: %v", err)
	}
	for _, tc := range cases {
		dir := filepath.Join(out, "v1", "packages", tc.name, "1.0.0")
		filename := tc.name + "-1.0.0-any.zip"
		got, err := os.ReadFile(filepath.Join(dir, filename))
		if err != nil {
			t.Fatalf("staged package %s: %v", tc.name, err)
		}
		wantPkg := packages[protocol15PackagePath(tc.name, "1.0.0", tc.source, tc.coreTag, filename)]
		if !bytes.Equal(got, wantPkg) {
			t.Errorf("staged package %s differs from source package", tc.name)
		}
		for _, file := range []string{"release.json", "plugin.json"} {
			if _, err := os.Stat(filepath.Join(dir, file)); err != nil {
				t.Errorf("staged %s/%s: %v", tc.name, file, err)
			}
		}
	}
}

func TestVerifyRejectsProtocol15MetadataMismatch(t *testing.T) {
	office := protocol15Fixture(t, "office-preview", "plugin")
	feishu := protocol15Fixture(t, "feishu", "plugin")
	cases := []struct {
		name      string
		release   string
		manifest  []byte
		extra     string
		wantError string
	}{
		{name: "app false on app release", release: "office-preview", manifest: office,
			extra: `,"app":false`, wantError: "release.json app"},
		{name: "app true on plugin without app", release: "feishu", manifest: feishu,
			extra: `,"app":true`, wantError: "release.json app"},
		{name: "fileExtensions misses a handler extension", release: "office-preview", manifest: office,
			extra: `,"fileExtensions":[".docx",".xlsx"]`, wantError: "release.json fileExtensions"},
		{name: "fileExtensions has an extra extension", release: "office-preview", manifest: office,
			extra: `,"fileExtensions":[".docx",".pptx",".xlsx",".pdf"]`, wantError: "release.json fileExtensions"},
		{name: "fileExtensions is not an array", release: "office-preview", manifest: office,
			extra: `,"fileExtensions":".docx"`, wantError: "release.json fileExtensions"},
		{name: "fileExtensions is reordered", release: "office-preview", manifest: office,
			extra: `,"fileExtensions":[".docx",".xlsx",".pptx"]`, wantError: "release.json fileExtensions"},
		{name: "fileExtensions repeats an extension", release: "office-preview", manifest: office,
			extra: `,"fileExtensions":[".docx",".docx",".pptx",".xlsx"]`, wantError: "release.json fileExtensions"},
		{name: "notifyEvents misses an event", release: "feishu", manifest: feishu,
			extra: `,"notifyEvents":["authz_pending","delegation_done","delegation_failed"]`, wantError: "release.json notifyEvents"},
		{name: "notifyEvents has an extra event", release: "feishu", manifest: feishu,
			extra:     `,"notifyEvents":["authz_pending","delegation_done","delegation_failed","machine_offline","other"]`,
			wantError: "release.json notifyEvents"},
		{name: "notifyEvents is not an array", release: "feishu", manifest: feishu,
			extra: `,"notifyEvents":"authz_pending"`, wantError: "release.json notifyEvents"},
		{name: "notifyEvents reorders events", release: "feishu", manifest: feishu,
			extra:     `,"notifyEvents":["delegation_done","authz_pending","delegation_failed","machine_offline"]`,
			wantError: "release.json notifyEvents"},
		{name: "app is null", release: "office-preview", manifest: office,
			extra: `,"app":null`, wantError: "release.json app"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root, _ := fixture(t)
			pkg := []byte("package")
			writeProtocol15Release(t, root, tc.release, "official", "", "", tc.manifest, pkg, tc.extra)
			if _, _, err := loadSources(root); err == nil || !strings.Contains(err.Error(), tc.wantError) {
				t.Fatalf("verify error = %v, want %q", err, tc.wantError)
			}
		})
	}
}

func TestVerifyRejectsDuplicateReleaseKeys(t *testing.T) {
	feishu := protocol15Fixture(t, "feishu", "plugin")
	pkg := []byte("package")
	base := protocol15ReleaseJSON(t, "feishu", "official", "", "", feishu, pkg, "")
	noProtocol := releaseWithProtocol(t, base, "")
	nested := bytes.Replace(base, []byte(`"platform":"any"`), []byte(`"platform":"any","PLATFORM":"other"`), 1)
	if bytes.Equal(nested, base) {
		t.Fatal("nested duplicate edit did not apply")
	}
	const notifyEventsJSON = `["authz_pending","delegation_done","delegation_failed","machine_offline"]`
	cases := []struct {
		name    string
		release []byte
	}{
		{name: "app first value wrong type", release: appendReleaseFields(t, base, `"app":"false","app":false`)},
		{name: "app conflicting values", release: appendReleaseFields(t, base, `"app":true,"app":false`)},
		{name: "app case-insensitive duplicate", release: appendReleaseFields(t, base, `"APP":"false","app":false`)},
		{name: "app escaped duplicate", release: appendReleaseFields(t, base, `"\u0061pp":"false","app":false`)},
		{name: "fileExtensions first value wrong type", release: appendReleaseFields(t, base, `"fileExtensions":"bad","fileExtensions":[]`)},
		{name: "fileExtensions conflicting values", release: appendReleaseFields(t, base, `"fileExtensions":[".pdf"],"fileExtensions":[]`)},
		{name: "notifyEvents first value wrong type", release: appendReleaseFields(t, base, `"notifyEvents":"bad","notifyEvents":`+notifyEventsJSON)},
		{name: "notifyEvents conflicting values", release: appendReleaseFields(t, base, `"notifyEvents":["authz_pending"],"notifyEvents":`+notifyEventsJSON)},
		{name: "protocol first value wrong type", release: appendReleaseFields(t, noProtocol, `"protocol":1.5,"protocol":"1.5"`)},
		{name: "protocol conflicting values", release: appendReleaseFields(t, noProtocol, `"protocol":"1.4","protocol":"1.5"`)},
		{name: "nested artifact object duplicate", release: nested},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root, _ := fixture(t)
			dir := filepath.Join(root, "releases", "feishu", "1.0.0")
			if err := os.MkdirAll(dir, 0755); err != nil {
				t.Fatal(err)
			}
			writeFixture(t, filepath.Join(dir, "plugin.json"), feishu)
			writeFixture(t, filepath.Join(dir, "release.json"), tc.release)
			if _, _, err := loadSources(root); err == nil || !strings.Contains(err.Error(), "duplicate JSON key") {
				t.Fatalf("verify error = %v, want duplicate JSON key rejection", err)
			}
			if _, err := buildIndex(root, "", "", time.Now().UTC()); err == nil || !strings.Contains(err.Error(), "duplicate JSON key") {
				t.Fatalf("build error = %v, want duplicate JSON key rejection", err)
			}
		})
	}
}

func TestVerifyRejectsInvalidProtocolPair(t *testing.T) {
	feishu := protocol15Fixture(t, "feishu", "plugin")
	withProtocol := func(protocol any) []byte {
		return mutateManifest(t, feishu, func(kite map[string]any) { kite["protocol"] = protocol })
	}
	withoutProtocol := mutateManifest(t, feishu, func(kite map[string]any) { delete(kite, "protocol") })
	pkg := []byte("package")
	cases := []struct {
		name            string
		manifest        []byte
		releaseProtocol string
		wantError       string
	}{
		{name: "release 1.4 manifest 1.5", manifest: feishu, releaseProtocol: `"1.4"`, wantError: "must match plugin.json protocol"},
		{name: "release 1.5 manifest 1.4", manifest: withProtocol("1.4"), releaseProtocol: `"1.5"`, wantError: "must match plugin.json protocol"},
		{name: "release protocol missing", manifest: feishu, releaseProtocol: "", wantError: "release.json protocol"},
		{name: "manifest protocol missing", manifest: withoutProtocol, releaseProtocol: `"1.5"`, wantError: "plugin.json protocol is missing"},
		{name: "release protocol wrong type", manifest: feishu, releaseProtocol: `1.5`, wantError: "protocol"},
		{name: "manifest protocol wrong type", manifest: withProtocol(1.5), releaseProtocol: `"1.5"`, wantError: "decode plugin.json protocol"},
		{name: "both protocols unknown major", manifest: withProtocol("2.0"), releaseProtocol: `"2.0"`, wantError: "protocol"},
		{name: "both protocols overflow", manifest: withProtocol("1.9223372036854775808"), releaseProtocol: `"1.9223372036854775808"`, wantError: "protocol"},
		{name: "both protocols leading zero", manifest: withProtocol("1.05"), releaseProtocol: `"1.05"`, wantError: "protocol"},
		{name: "both protocols malformed", manifest: withProtocol("1.5.0"), releaseProtocol: `"1.5.0"`, wantError: "protocol"},
		{name: "release 1.4 manifest 1.05", manifest: withProtocol("1.05"), releaseProtocol: `"1.4"`, wantError: "protocol"},
		{name: "both protocols future 1.7", manifest: withProtocol("1.7"), releaseProtocol: `"1.7"`, wantError: "protocol"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root, _ := fixture(t)
			release := protocol15ReleaseJSON(t, "feishu", "official", "", "", tc.manifest, pkg, "")
			release = releaseWithProtocol(t, release, tc.releaseProtocol)
			dir := filepath.Join(root, "releases", "feishu", "1.0.0")
			if err := os.MkdirAll(dir, 0755); err != nil {
				t.Fatal(err)
			}
			writeFixture(t, filepath.Join(dir, "plugin.json"), tc.manifest)
			writeFixture(t, filepath.Join(dir, "release.json"), release)
			if _, _, err := loadSources(root); err == nil || !strings.Contains(strings.ToLower(err.Error()), strings.ToLower(tc.wantError)) {
				t.Fatalf("verify error = %v, want %q", err, tc.wantError)
			}
		})
	}
}

func TestVerifyAllowsLegacyManifestFutureFieldShapes(t *testing.T) {
	feishu := protocol15Fixture(t, "feishu", "plugin")
	feishuLegacy := mutateManifest(t, feishu, func(kite map[string]any) {
		kite["protocol"] = "1.4"
		kite["notify"] = "ignored"
	})
	office := protocol15Fixture(t, "office-preview", "plugin")
	officeLegacy := mutateManifest(t, office, func(kite map[string]any) {
		kite["protocol"] = "1.4"
		kite["app"].(map[string]any)["fileHandlers"] = true
	})
	cases := []struct {
		name        string
		releaseName string
		manifest    []byte
		mcp         []byte
		extra       string
	}{
		{
			name: "1.4 notify string ignored", releaseName: "feishu",
			manifest: feishuLegacy, mcp: protocol15Fixture(t, "feishu", "mcp"), extra: `,"app":false`,
		},
		{
			name: "1.4 fileHandlers bool ignored", releaseName: "office-preview",
			manifest: officeLegacy, mcp: protocol15Fixture(t, "office-preview", "mcp"), extra: `,"app":true`,
		},
		{
			name: "1.4 empty metadata arrays", releaseName: "feishu",
			manifest: feishuLegacy, mcp: protocol15Fixture(t, "feishu", "mcp"),
			extra: `,"app":false,"fileExtensions":[],"notifyEvents":[]`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			release := protocol15ReleaseJSON(t, tc.releaseName, "official", "", "", tc.manifest, []byte("package"), tc.extra)
			release = releaseWithProtocol(t, release, `"1.4"`)
			if _, err := manifest.Parse(tc.manifest, tc.mcp); err != nil {
				t.Fatalf("SDK rejected the legacy manifest: %v", err)
			}
			root, _ := fixture(t)
			dir := filepath.Join(root, "releases", tc.releaseName, "1.0.0")
			if err := os.MkdirAll(dir, 0755); err != nil {
				t.Fatal(err)
			}
			writeFixture(t, filepath.Join(dir, "plugin.json"), tc.manifest)
			writeFixture(t, filepath.Join(dir, "release.json"), release)
			releases, _, err := loadSources(root)
			if err != nil {
				t.Fatalf("verify rejected the legacy manifest: %v", err)
			}
			if len(releases) != 1 || releases[0].Protocol != "1.4" {
				t.Fatalf("sources = %+v, want one 1.4 release", releases)
			}
		})
	}
}

func TestFetchCoreRejectsDuplicateReleaseKeys(t *testing.T) {
	opsManifest, err := os.ReadFile("testdata/ops-plugin.json")
	if err != nil {
		t.Fatal(err)
	}
	pkg := fixtureZIP(t, map[string][]byte{"plugin.json": opsManifest})
	release := fmt.Appendf(nil, `{"name":"ops","version":"1.0.0","name":"ops","protocol":"1.1","source":"official",
		"manifestSha256":"%x","artifacts":[{"platform":"any","url":"https://plugins.lumenlan.com/v1/packages/ops/1.0.0/ops-1.0.0.zip","sha256":"%x"}]}`,
		sha256.Sum256(opsManifest), sha256.Sum256(pkg))
	listing := `{"tag_name":"v0.51.0","draft":false,"prerelease":false,"assets":[{"name":"ops-release.json"},{"name":"ops-1.0.0.zip"}]}`
	const base = "/lumenlanai/kite/releases/download/v0.51.0/"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		switch req.URL.Path {
		case "/repos/lumenlanai/kite/releases/tags/v0.51.0":
			w.Write([]byte(listing))
		case base + "ops-release.json":
			w.Write(release)
		case base + "ops-1.0.0.zip":
			w.Write(pkg)
		default:
			http.NotFound(w, req)
		}
	}))
	defer server.Close()
	root, _ := fixture(t)
	if err := newPackageFetcher(server.URL).fetchCore(root); err == nil || !strings.Contains(err.Error(), "duplicate JSON key") {
		t.Fatalf("fetch-core error = %v, want duplicate JSON key rejection", err)
	}
}

func TestProtocol15ReleaseMetadataIsOptional(t *testing.T) {
	root, _ := fixture(t)
	manifest := protocol15Fixture(t, "feishu", "plugin")
	pkg := []byte("package")
	releaseJSON := writeProtocol15Release(t, root, "feishu", "official", "", "", manifest, pkg, "")
	releases, _, err := loadSources(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(releases) != 1 || !bytes.Equal(releases[0].JSON, releaseJSON) {
		t.Fatal("loadSources rewrote the release without optional metadata")
	}
	index, err := buildIndex(root, "", "", time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	listed := index.ProtocolReleases["1.5"]
	if len(listed) != 1 {
		t.Fatalf("protocolReleases[\"1.5\"] = %d, want 1", len(listed))
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(listed[0], &fields); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"app", "fileExtensions", "notifyEvents"} {
		if _, present := fields[key]; present {
			t.Errorf("index gained optional field %q that release.json omitted", key)
		}
	}
}

func TestCheckPackagesRejectsInvalidProtocol15Packages(t *testing.T) {
	view, err := os.ReadFile("testdata/peeknote-main.html")
	if err != nil {
		t.Fatal(err)
	}
	feishu := protocol15Fixture(t, "feishu", "plugin")
	feishuMissingConfirm := bytes.Replace(feishu, []byte(`"confirmWrite": true`), []byte(`"confirmWrite": false`), 1)
	if bytes.Equal(feishuMissingConfirm, feishu) {
		t.Fatal("feishu fixture edit did not apply")
	}
	office := protocol15Fixture(t, "office-preview", "plugin")
	officeBadHandler := bytes.Replace(office, []byte(`"view": "docx"`), []byte(`"view": "missing"`), 1)
	if bytes.Equal(officeBadHandler, office) {
		t.Fatal("office-preview fixture edit did not apply")
	}
	plain := []byte(plainFileHandlerManifest)
	plainBadHandler := bytes.Replace(plain, []byte(`"view": "main", "extensions"`), []byte(`"view": "missing", "extensions"`), 1)
	if bytes.Equal(plainBadHandler, plain) {
		t.Fatal("plainview manifest edit did not apply")
	}
	action := protocol15Fixture(t, "action-insights", "plugin")
	officeExtractNoEnglish := mutateManifest(t, office, func(kite map[string]any) {
		kite["app"].(map[string]any)["uses"] = []any{}
		tools := kite["tools"].(map[string]any)
		label := tools["extract_text"].(map[string]any)["label"].(map[string]any)
		delete(label, "en")
	})
	withoutMarker := bytes.Replace(view, []byte(` data-kite-ui="0.51.0"`), nil, 1)
	if bytes.Equal(withoutMarker, view) {
		t.Fatal("view fixture edit did not apply")
	}
	cases := []struct {
		name      string
		release   string
		source    string
		origin    string
		coreTag   string
		manifest  []byte
		mcp       []byte
		view      []byte
		wantError string
	}{
		{
			name: "notify sendTool missing confirmWrite", release: "feishu", source: "official",
			manifest: feishuMissingConfirm, mcp: protocol15Fixture(t, "feishu", "mcp"), view: view,
			wantError: "notify.sendTool",
		},
		{
			name: "invalid fileHandlers view", release: "office-preview", source: "official",
			manifest: officeBadHandler, mcp: protocol15Fixture(t, "office-preview", "mcp"), view: view,
			wantError: "app.fileHandlers.0.view",
		},
		{
			name: "invalid fileHandlers in app with empty uses", release: "plainview", source: "official",
			manifest: plainBadHandler, mcp: []byte(emptyMCPJSON), view: view,
			wantError: "app.fileHandlers.0.view",
		},
		{
			name: "extractTool missing English label with empty uses", release: "office-preview", source: "official",
			manifest: officeExtractNoEnglish, mcp: protocol15Fixture(t, "office-preview", "mcp"), view: view,
			wantError: "app tool extract_text needs a risk and zh/en labels",
		},
		{
			name: "bundled action-insights without data-kite-ui", release: "action-insights",
			source: "builtin", origin: originCoreRelease, coreTag: "v0.55.0",
			manifest: action, mcp: protocol15Fixture(t, "action-insights", "mcp"), view: withoutMarker,
			wantError: "must carry data-kite-ui",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			pkg := protocol15Package(t, tc.release, tc.manifest, tc.mcp, tc.view)
			releaseJSON := protocol15ReleaseJSON(t, tc.release, tc.source, tc.origin, tc.coreTag, tc.manifest, pkg, "")
			var apps []string
			if tc.origin != "" {
				apps = []string{tc.release}
			}
			release, err := checkRelease(releaseJSON, tc.manifest, tc.release, "1.0.0", apps)
			if err != nil {
				t.Fatalf("checkRelease: %v", err)
			}
			filename := tc.release + "-1.0.0-any.zip"
			path := protocol15PackagePath(tc.release, "1.0.0", tc.source, tc.coreTag, filename)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				if req.URL.Path != path {
					t.Errorf("unexpected package request: %s", req.URL.Path)
					http.NotFound(w, req)
					return
				}
				w.Write(pkg)
			}))
			defer server.Close()
			err = newPackageFetcher(server.URL).checkPackages([]releaseSource{release}, false)
			if err == nil || !strings.Contains(err.Error(), tc.wantError) {
				t.Fatalf("check-packages error = %v, want %q", err, tc.wantError)
			}
		})
	}
}

// TestOldCoreV0542ReadsProtocol15Index decodes and filters a directory as Kite core
// v0.54.2 did: its Release has no app/fileExtensions/notifyEvents fields, it accepts
// every protocol up to 1.4, and it removes duplicate name/version pairs across slots.
func TestOldCoreV0542ReadsProtocol15Index(t *testing.T) {
	type oldArtifact struct {
		Platform string `json:"platform"`
		URL      string `json:"url"`
		SHA256   string `json:"sha256"`
	}
	type oldRelease struct {
		Name           string        `json:"name"`
		Version        string        `json:"version"`
		Protocol       string        `json:"protocol"`
		MinCore        string        `json:"minCore,omitempty"`
		Source         string        `json:"source"`
		ManifestSHA256 string        `json:"manifestSha256"`
		Artifacts      []oldArtifact `json:"artifacts"`
	}
	type oldBuiltin struct {
		Name     string   `json:"name"`
		Editions []string `json:"editions"`
	}
	type oldRevocation struct {
		Name     string          `json:"name"`
		Versions []string        `json:"versions"`
		Reason   json.RawMessage `json:"reason"`
	}
	type oldReserved struct {
		Name       string `json:"name"`
		ToolPrefix string `json:"toolPrefix"`
	}
	type oldDocument struct {
		GeneratedAt      time.Time               `json:"generatedAt"`
		Plugins          []oldRelease            `json:"plugins"`
		Builtin          []oldBuiltin            `json:"builtin"`
		Revoked          []oldRevocation         `json:"revoked"`
		Reserved         []oldReserved           `json:"reserved"`
		ProtocolReleases map[string][]oldRelease `json:"protocolReleases"`
	}
	oldProtocolSupported := func(protocol string) bool {
		match := protocolPattern.FindStringSubmatch(protocol)
		if match == nil || match[1] != "1" {
			return false
		}
		minor, err := strconv.ParseUint(match[2], 10, 64)
		return err == nil && minor <= 4
	}
	validSHA := func(value string) bool {
		if len(value) != 64 {
			return false
		}
		_, err := hex.DecodeString(value)
		return err == nil
	}
	oldCoreValid := func(release oldRelease) bool {
		if !namePattern.MatchString(release.Name) || len(release.Version) > 64 || !validVersion(release.Version) ||
			!validSHA(release.ManifestSHA256) || (release.Source != "official" && release.Source != "builtin") ||
			len(release.Artifacts) == 0 {
			return false
		}
		platforms := make(map[string]bool)
		for _, artifact := range release.Artifacts {
			if !validArtifactURL(artifact.URL, release.Name, release.Version) || !validSHA(artifact.SHA256) ||
				artifact.Platform == "" || platforms[artifact.Platform] {
				return false
			}
			platforms[artifact.Platform] = true
		}
		return true
	}
	oldAcceptedReleases := func(document oldDocument) []oldRelease {
		listed := slices.Clone(document.Plugins)
		protocols := make([]string, 0, len(document.ProtocolReleases))
		for protocol := range document.ProtocolReleases {
			protocols = append(protocols, protocol)
		}
		slices.Sort(protocols)
		for _, protocol := range protocols {
			listed = append(listed, document.ProtocolReleases[protocol]...)
		}
		counts := make(map[[2]string]int, len(listed))
		for _, release := range listed {
			counts[[2]string{release.Name, release.Version}]++
		}
		var accepted []oldRelease
		for _, release := range listed {
			if oldProtocolSupported(release.Protocol) && counts[[2]string{release.Name, release.Version}] == 1 && oldCoreValid(release) {
				accepted = append(accepted, release)
			}
		}
		return accepted
	}

	root, _ := fixture(t)
	served := fstest.MapFS{}
	for version, protocol := range map[string]string{"1.0.0": "1.0", "1.1.0": "1.1", "1.3.0": "1.3"} {
		quill := fmt.Appendf(nil, `{"$schema":"https://agent-plugins.org/schemas/1.0.0/plugin.schema.json","name":"quill","version":%q,
			"extensions":{"com.lumenlan.kite":{"protocol":%q,"toolPrefix":"quill","displayName":{"zh":"羽毛笔","en":"Quill"},
			"description":{"zh":"写短文","en":"Write short pieces"},"category":"product","tools":{}}}}`, version, protocol)
		publishPackage(t, root, served, map[string][]byte{"plugin.json": quill, "mcp.json": []byte(emptyMCPJSON)}, "")
	}
	office := mutateManifest(t, protocol15Fixture(t, "office-preview", "plugin"), func(kite map[string]any) {
		tools := kite["tools"].(map[string]any)
		tools["send_message"] = map[string]any{
			"server": "office", "risk": "write", "confirmWrite": true,
			"label": map[string]any{"zh": "发送消息", "en": "Send message"},
		}
		kite["notify"] = map[string]any{
			"sendTool": "send_message",
			"events":   []any{"authz_pending", "machine_offline"},
		}
	})
	publishPackage(t, root, served, map[string][]byte{"plugin.json": office,
		"mcp.json": protocol15Fixture(t, "office-preview", "mcp"), "skills/office-preview/SKILL.md": []byte("# Guide\n")},
		`,"app":true,"fileExtensions":[".docx",".pptx",".xlsx"],"notifyEvents":["authz_pending","machine_offline"]`)

	indexPath := writeBuiltIndex(t, root)
	if err := packagedFetcher(t, served).summarize(root, indexPath, t.TempDir()); err != nil {
		t.Fatal(err)
	}
	published, err := os.ReadFile(indexPath)
	if err != nil {
		t.Fatal(err)
	}
	var index directory
	if err := json.Unmarshal(published, &index); err != nil || len(index.Summaries) != 4 {
		t.Errorf("top-level summaries = %+v, %v", index.Summaries, err)
	}
	if err := checkImmutable(root, indexPath); err != nil {
		t.Fatal(err)
	}
	if len(index.Plugins) != 2 || len(index.ProtocolReleases["1.3"]) != 1 || len(index.ProtocolReleases["1.5"]) != 1 {
		t.Fatalf("built index plugins=%d 1.3=%d 1.5=%d", len(index.Plugins),
			len(index.ProtocolReleases["1.3"]), len(index.ProtocolReleases["1.5"]))
	}
	var document oldDocument
	if err := json.Unmarshal(published, &document); err != nil {
		t.Fatalf("v0.54.2 decode failed: %v", err)
	}
	if len(document.Plugins) != 2 || len(document.ProtocolReleases["1.3"]) != 1 || len(document.ProtocolReleases["1.5"]) != 1 {
		t.Fatalf("decoded plugins=%d 1.3=%d 1.5=%d", len(document.Plugins),
			len(document.ProtocolReleases["1.3"]), len(document.ProtocolReleases["1.5"]))
	}
	if got := document.ProtocolReleases["1.5"][0]; got.Name != "office-preview" || got.Version != "1.0.0" ||
		got.Protocol != "1.5" || len(got.Artifacts) != 1 {
		t.Fatalf("decoded 1.5 release = %+v", got)
	}
	raw15, err := os.ReadFile(filepath.Join(root, "releases", "office-preview", "1.0.0", "release.json"))
	if err != nil {
		t.Fatal(err)
	}
	var want15 oldRelease
	if err := json.Unmarshal(raw15, &want15); err != nil {
		t.Fatal(err)
	}
	got15JSON, err := json.Marshal(document.ProtocolReleases["1.5"][0])
	if err != nil {
		t.Fatal(err)
	}
	want15JSON, err := json.Marshal(want15)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got15JSON, want15JSON) {
		t.Fatalf("v0.54.2 decoded 1.5 release = %s, want %s", got15JSON, want15JSON)
	}

	expected := make(map[string]string)
	for _, version := range []string{"1.0.0", "1.1.0", "1.3.0"} {
		raw, err := os.ReadFile(filepath.Join(root, "releases", "quill", version, "release.json"))
		if err != nil {
			t.Fatal(err)
		}
		var want oldRelease
		if err := json.Unmarshal(raw, &want); err != nil {
			t.Fatal(err)
		}
		encoded, err := json.Marshal(want)
		if err != nil {
			t.Fatal(err)
		}
		expected[version] = string(encoded)
	}
	accepted := oldAcceptedReleases(document)
	if len(accepted) != 3 {
		t.Fatalf("v0.54.2 accepted %d releases, want 3: %+v", len(accepted), accepted)
	}
	for _, release := range accepted {
		if release.Name != "quill" {
			t.Fatalf("v0.54.2 accepted unexpected release %s/%s", release.Name, release.Version)
		}
		encoded, err := json.Marshal(release)
		if err != nil {
			t.Fatal(err)
		}
		if want, ok := expected[release.Version]; !ok || string(encoded) != want {
			t.Errorf("v0.54.2 decoded %s = %s, want %s", release.Version, encoded, want)
		}
	}

	// The same release listed in the 1.3 and 1.5 slots is ambiguous; v0.54.2 drops both entries.
	duplicated := index
	duplicated.ProtocolReleases = make(map[string][]json.RawMessage, len(index.ProtocolReleases))
	for protocol, releases := range index.ProtocolReleases {
		duplicated.ProtocolReleases[protocol] = slices.Clone(releases)
	}
	duplicated.ProtocolReleases["1.5"] = append(duplicated.ProtocolReleases["1.5"], index.ProtocolReleases["1.3"][0])
	var duplicateDoc oldDocument
	if err := json.Unmarshal(directoryBytes(t, duplicated), &duplicateDoc); err != nil {
		t.Fatalf("v0.54.2 decode of cross-slot duplicate failed: %v", err)
	}
	var duplicateVersions []string
	for _, release := range oldAcceptedReleases(duplicateDoc) {
		if release.Name != "quill" {
			t.Fatalf("v0.54.2 accepted unexpected release %s/%s", release.Name, release.Version)
		}
		duplicateVersions = append(duplicateVersions, release.Version)
	}
	slices.Sort(duplicateVersions)
	if !slices.Equal(duplicateVersions, []string{"1.0.0", "1.1.0"}) {
		t.Fatalf("v0.54.2 accepted versions with cross-slot duplicate = %v, want [1.0.0 1.1.0]", duplicateVersions)
	}
}

func TestCheckImmutableRejectsChangedPublishedRelease(t *testing.T) {
	root, _ := fixture(t)
	dir := addRelease(t, root, "1.0.0")
	releases, _, err := loadSources(root)
	if err != nil {
		t.Fatal(err)
	}
	previous := filepath.Join(t.TempDir(), "previous.json")
	if err := writeJSON(previous, directory{Plugins: []json.RawMessage{releases[0].JSON}}); err != nil {
		t.Fatal(err)
	}
	if err := checkImmutable(root, previous); err != nil {
		t.Fatalf("baseline check-immutable: %v", err)
	}
	releasePath := filepath.Join(dir, "release.json")
	data, err := os.ReadFile(releasePath)
	if err != nil {
		t.Fatal(err)
	}
	oldSHA := fmt.Sprintf("%064x", 1)
	newSHA := strings.Repeat("a", 64)
	changed := bytes.Replace(data, []byte(oldSHA), []byte(newSHA), 1)
	if bytes.Equal(changed, data) {
		t.Fatal("release sha256 edit did not apply")
	}
	writeFixture(t, releasePath, changed)
	if err := checkImmutable(root, previous); err == nil || !strings.Contains(err.Error(), "quill/1.0.0: artifacts[0].sha256") {
		t.Fatalf("check-immutable after rewriting published sha256 = %v, want artifacts[0].sha256 error", err)
	}
}

func TestRepositoryReleasesVerifyAndImmutable(t *testing.T) {
	root := filepath.Join("..", "..")
	releases, _, err := loadSources(root)
	if err != nil {
		t.Fatalf("verify repository releases: %v", err)
	}
	if len(releases) == 0 {
		t.Fatal("repository has no releases")
	}
	index, err := buildIndex(root, "", "", time.Now().UTC())
	if err != nil {
		t.Fatalf("build repository index: %v", err)
	}
	previous := filepath.Join(t.TempDir(), "index.json")
	if err := writeJSON(previous, index); err != nil {
		t.Fatal(err)
	}
	if err := checkImmutable(root, previous); err != nil {
		t.Fatalf("check-immutable over repository releases: %v", err)
	}
}
