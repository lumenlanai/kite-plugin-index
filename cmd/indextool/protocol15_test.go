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
	"slices"
	"strings"
	"testing"
	"time"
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

// TestOldCoreV0542ReadsProtocol15Index decodes a directory as Kite core v0.54.2 did:
// its Release has no app/fileExtensions/notifyEvents fields, and it accepts only
// protocols up to 1.4. The 1.5 slot and extension fields must not break decoding or
// disturb the existing 1.0, 1.1 and 1.3 releases.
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
	oldProtocolSupported := func(protocol string) bool {
		match := protocolPattern.FindStringSubmatch(protocol)
		if match == nil || match[1] != "1" {
			return false
		}
		switch match[2] {
		case "0", "1", "2", "3", "4":
			return true
		}
		return false
	}

	root, _ := fixture(t)
	for version, protocol := range map[string]string{"1.0.0": "1.0", "1.1.0": "1.1", "1.3.0": "1.3"} {
		dir := addRelease(t, root, version)
		path := filepath.Join(dir, "release.json")
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		writeFixture(t, path, bytes.Replace(data, []byte(`"protocol":"1.0"`), []byte(`"protocol":"`+protocol+`"`), 1))
	}
	office := protocol15Fixture(t, "office-preview", "plugin")
	writeProtocol15Release(t, root, "office-preview", "official", "", "", office, []byte("package"),
		`,"app":true,"fileExtensions":[".docx",".pptx",".xlsx"]`)

	index, err := buildIndex(root, "", "", time.Date(2026, time.December, 29, 0, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	if len(index.Plugins) != 2 || len(index.ProtocolReleases["1.3"]) != 1 || len(index.ProtocolReleases["1.5"]) != 1 {
		t.Fatalf("built index plugins=%d 1.3=%d 1.5=%d", len(index.Plugins),
			len(index.ProtocolReleases["1.3"]), len(index.ProtocolReleases["1.5"]))
	}
	data := directoryBytes(t, index)

	var document struct {
		GeneratedAt      time.Time               `json:"generatedAt"`
		Plugins          []oldRelease            `json:"plugins"`
		Builtin          []oldBuiltin            `json:"builtin"`
		Revoked          []oldRevocation         `json:"revoked"`
		Reserved         []oldReserved           `json:"reserved"`
		ProtocolReleases map[string][]oldRelease `json:"protocolReleases"`
	}
	if err := json.Unmarshal(data, &document); err != nil {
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
	var accepted []oldRelease
	for _, release := range document.Plugins {
		if oldProtocolSupported(release.Protocol) {
			accepted = append(accepted, release)
		}
	}
	var protocols []string
	for protocol := range document.ProtocolReleases {
		protocols = append(protocols, protocol)
	}
	slices.Sort(protocols)
	for _, protocol := range protocols {
		for _, release := range document.ProtocolReleases[protocol] {
			if oldProtocolSupported(release.Protocol) {
				accepted = append(accepted, release)
			}
		}
	}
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
