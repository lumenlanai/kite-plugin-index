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

	"github.com/lumenlanai/kite/pluginsdk/manifest"
)

const protocol16FixtureDir = "testdata/protocol-1.6"

var protocol16AllPermissions = []string{
	"conversations",
	"action_files",
	"ops_view",
	"ops_act",
	"flow_runs",
	"action_insights",
	"debug_manage",
	"container_manage",
	"dispatch_policy_manage",
	"rules_manage",
	"action_manage",
	"action_files_manage",
}

var protocol15Permissions = []string{
	"conversations",
	"action_files",
	"ops_view",
	"ops_act",
	"flow_runs",
	"action_insights",
}

func protocol16Fixture(t *testing.T, name, kind string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(protocol16FixtureDir, name+"."+kind+".json"))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func protocol16Manifest(t *testing.T, protocol string, configure func(app map[string]any)) []byte {
	t.Helper()
	base := protocol16Fixture(t, "action-insights", "plugin")
	return mutateManifest(t, base, func(kite map[string]any) {
		kite["protocol"] = protocol
		if configure == nil {
			return
		}
		app, ok := kite["app"].(map[string]any)
		if !ok {
			t.Fatal("manifest has no app object")
		}
		configure(app)
	})
}

func setManifestPermissions(app map[string]any, permissions []string) {
	values := make([]any, len(permissions))
	for i, permission := range permissions {
		values[i] = permission
	}
	app["permissions"] = values
}

func protocol16Package(t *testing.T, name string, manifestJSON, mcp, view []byte) []byte {
	t.Helper()
	entries := map[string][]byte{"plugin.json": manifestJSON, "mcp.json": mcp}
	for _, file := range protocol15ViewFiles(t, manifestJSON) {
		entries[file] = view
	}
	if needsGuide(manifestJSON) {
		entries["skills/"+name+"/SKILL.md"] = []byte("# Guide\n")
	}
	return fixtureZIP(t, entries)
}

func protocol16ReleaseJSON(t *testing.T, name, version, protocol, source, origin, coreTag string, manifestJSON, pkg []byte) []byte {
	t.Helper()
	filename := name + "-" + version + ".zip"
	artifacts := []artifact{{
		Platform: "any",
		URL:      "https://plugins.lumenlan.com/v1/packages/" + name + "/" + version + "/" + filename,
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
	return fmt.Appendf(nil, `{"name":%q,"version":%q,"protocol":%q,"source":%q%s,"manifestSha256":"%x","artifacts":%s}`,
		name, version, protocol, source, originJSON, sha256.Sum256(manifestJSON), artifactJSON)
}

func writeProtocol16Release(t *testing.T, root, name, version, protocol, source, origin, coreTag string, manifestJSON, pkg []byte) []byte {
	t.Helper()
	dir := filepath.Join(root, "releases", name, version)
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	data := protocol16ReleaseJSON(t, name, version, protocol, source, origin, coreTag, manifestJSON, pkg)
	writeFixture(t, filepath.Join(dir, "plugin.json"), manifestJSON)
	writeFixture(t, filepath.Join(dir, "release.json"), data)
	return data
}

func protocol16PackagePath(name, version, source, coreTag string) string {
	filename := name + "-" + version + ".zip"
	if source == "builtin" {
		return "/lumenlanai/kite/releases/download/" + coreTag + "/" + filename
	}
	return "/lumenlanai/kite-plugin-" + name + "/releases/download/v" + version + "/" + filename
}

// P1: protocol 1.6 manifests: six new permissions, a limit of twelve, layout and placement.
func TestProtocol16Manifest(t *testing.T) {
	mcp := protocol16Fixture(t, "action-insights", "mcp")

	t.Run("valid twelve permissions with layout and placement", func(t *testing.T) {
		data := protocol16Manifest(t, "1.6", func(app map[string]any) {
			setManifestPermissions(app, protocol16AllPermissions)
			app["layout"] = "workspace"
			app["placement"] = []any{"actions"}
		})
		m, err := manifest.Parse(data, mcp)
		if err != nil {
			t.Fatalf("parse protocol 1.6 manifest: %v", err)
		}
		if m.Protocol != "1.6" || len(m.App.Permissions) != 12 ||
			!slices.Equal(m.App.Permissions, protocol16AllPermissions) ||
			m.App.Layout != "workspace" || !slices.Equal(m.App.Placement, []string{"actions"}) {
			t.Fatalf("parsed protocol 1.6 app = %+v", m.App)
		}
	})

	t.Run("valid fixture with default layout", func(t *testing.T) {
		data := protocol16Fixture(t, "action-insights", "plugin")
		m, err := manifest.Parse(data, mcp)
		if err != nil {
			t.Fatalf("parse protocol 1.6 fixture: %v", err)
		}
		if m.Protocol != "1.6" || m.App.Layout != "standard" || len(m.App.Placement) != 0 ||
			!slices.Contains(m.App.Permissions, "dispatch_policy_manage") ||
			!slices.Contains(m.App.Permissions, "rules_manage") {
			t.Fatalf("parsed protocol 1.6 fixture app = %+v", m.App)
		}
	})

	t.Run("protocol 1.5 accepts its six permissions", func(t *testing.T) {
		data := protocol16Manifest(t, "1.5", func(app map[string]any) {
			setManifestPermissions(app, protocol15Permissions)
		})
		m, err := manifest.Parse(data, mcp)
		if err != nil {
			t.Fatalf("parse protocol 1.5 manifest: %v", err)
		}
		if len(m.App.Permissions) != 6 || !slices.Equal(m.App.Permissions, protocol15Permissions) {
			t.Fatalf("parsed protocol 1.5 permissions = %v", m.App.Permissions)
		}
	})

	cases := []struct {
		name      string
		manifest  []byte
		wantError string
	}{
		{
			name: "more than twelve permission entries",
			manifest: protocol16Manifest(t, "1.6", func(app map[string]any) {
				setManifestPermissions(app, append(slices.Clone(protocol16AllPermissions), "action_files"))
			}),
			wantError: "app.permissions",
		},
		{
			name: "unknown permission",
			manifest: protocol16Manifest(t, "1.6", func(app map[string]any) {
				setManifestPermissions(app, append(slices.Clone(protocol16AllPermissions), "future_manage"))
			}),
			wantError: "app.permissions",
		},
		{
			name: "new permission on protocol 1.5",
			manifest: protocol16Manifest(t, "1.5", func(app map[string]any) {
				setManifestPermissions(app, append(slices.Clone(protocol15Permissions), "debug_manage"))
			}),
			wantError: "app.permissions",
		},
		{
			name: "invalid layout",
			manifest: protocol16Manifest(t, "1.6", func(app map[string]any) {
				app["layout"] = "fullscreen"
			}),
			wantError: "app.layout",
		},
		{
			name: "invalid placement",
			manifest: protocol16Manifest(t, "1.6", func(app map[string]any) {
				app["placement"] = []any{"sidebar"}
			}),
			wantError: "app.placement",
		},
		{
			name: "duplicate placement",
			manifest: protocol16Manifest(t, "1.6", func(app map[string]any) {
				app["placement"] = []any{"actions", "actions"}
			}),
			wantError: "app.placement",
		},
		{
			name:      "protocol 1.7",
			manifest:  protocol16Manifest(t, "1.7", nil),
			wantError: "plugin_protocol_unsupported",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := manifest.Parse(tc.manifest, mcp); err == nil || !strings.Contains(err.Error(), tc.wantError) {
				t.Fatalf("manifest.Parse error = %v, want %q", err, tc.wantError)
			}
		})
	}
}

func TestVerifyRejectsProtocol17(t *testing.T) {
	if minor, ok := protocolMinor("1.6"); !ok || minor != 6 {
		t.Fatalf("protocolMinor(\"1.6\") = %d, %t, want 6, true", minor, ok)
	}
	if _, ok := protocolMinor("1.7"); ok {
		t.Fatal("protocolMinor accepted protocol 1.7")
	}
	mcp := protocol16Fixture(t, "action-insights", "mcp")
	manifest17 := protocol16Manifest(t, "1.7", nil)
	if _, err := manifest.Parse(manifest17, mcp); err == nil || !strings.Contains(err.Error(), "plugin_protocol_unsupported") {
		t.Fatalf("manifest.Parse error = %v, want unsupported protocol 1.7", err)
	}
	root, _ := fixture(t)
	writeProtocol16Release(t, root, "action-insights", "1.1.0", "1.7", "official", "", "", manifest17, []byte("package"))
	if _, _, err := loadSources(root); err == nil || !strings.Contains(strings.ToLower(err.Error()), "protocol") {
		t.Fatalf("verify error = %v, want protocol 1.7 rejection", err)
	}
}

func TestProtocol16BuiltinAppPackages(t *testing.T) {
	view, err := os.ReadFile("testdata/peeknote-main.html")
	if err != nil {
		t.Fatal(err)
	}
	withoutMarker := bytes.Replace(view, []byte(` data-kite-ui="0.51.0"`), nil, 1)
	if bytes.Equal(withoutMarker, view) {
		t.Fatal("view fixture edit did not apply")
	}
	mcp := protocol16Fixture(t, "action-insights", "mcp")
	valid := protocol16Manifest(t, "1.6", func(app map[string]any) {
		setManifestPermissions(app, protocol16AllPermissions)
		app["layout"] = "workspace"
		app["placement"] = []any{"actions"}
	})
	unknownPermission := protocol16Manifest(t, "1.6", func(app map[string]any) {
		setManifestPermissions(app, append(slices.Clone(protocol16AllPermissions), "future_manage"))
	})
	badLayout := protocol16Manifest(t, "1.6", func(app map[string]any) {
		app["layout"] = "fullscreen"
	})
	badPlacement := protocol16Manifest(t, "1.6", func(app map[string]any) {
		app["placement"] = []any{"sidebar"}
	})
	cases := []struct {
		name      string
		manifest  []byte
		view      []byte
		wantError string
	}{
		{name: "valid built-in app", manifest: valid, view: view},
		{name: "missing data-kite-ui", manifest: valid, view: withoutMarker, wantError: "must carry data-kite-ui"},
		{name: "unknown permission in package", manifest: unknownPermission, view: view, wantError: "app.permissions"},
		{name: "invalid layout in package", manifest: badLayout, view: view, wantError: "app.layout"},
		{name: "invalid placement in package", manifest: badPlacement, view: view, wantError: "app.placement"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root, _ := fixture(t)
			writeFixture(t, filepath.Join(root, "core-apps.json"),
				[]byte(`[{"name":"action-insights","coreTag":"v0.56.0-rc1"}]`))
			pkg := protocol16Package(t, "action-insights", tc.manifest, mcp, tc.view)
			writeProtocol16Release(t, root, "action-insights", "1.1.0", "1.6", "builtin",
				originCoreRelease, "v0.56.0-rc1", tc.manifest, pkg)
			releases, _, err := loadSources(root)
			if err != nil {
				t.Fatalf("verify: %v", err)
			}
			path := protocol16PackagePath("action-insights", "1.1.0", "builtin", "v0.56.0-rc1")
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				if req.URL.Path != path {
					t.Errorf("unexpected package request: %s", req.URL.Path)
					http.NotFound(w, req)
					return
				}
				w.Write(pkg)
			}))
			defer server.Close()
			err = newPackageFetcher(server.URL).checkPackages(releases, true)
			if tc.wantError == "" {
				if err != nil {
					t.Fatalf("check-packages: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.wantError) {
				t.Fatalf("check-packages error = %v, want %q", err, tc.wantError)
			}
		})
	}
}

// P2: protocol 1.6 lands in its own protocolReleases slot without moving earlier releases.
func TestProtocol16IndexSlots(t *testing.T) {
	root, _ := fixture(t)
	slots := []struct {
		version  string
		protocol string
	}{
		{"1.0.0", "1.0"},
		{"1.1.0", "1.1"},
		{"1.2.0", "1.2"},
		{"1.3.0", "1.3"},
		{"1.4.0", "1.4"},
		{"1.5.0", "1.5"},
		{"1.6.0", "1.6"},
	}
	raw := make(map[string][]byte, len(slots))
	for _, slot := range slots {
		dir := addRelease(t, root, slot.version)
		changeReleaseProtocol(t, dir, slot.protocol)
		data, err := os.ReadFile(filepath.Join(dir, "release.json"))
		if err != nil {
			t.Fatal(err)
		}
		raw[slot.version] = data
	}
	index, err := buildIndex(root, "", "", time.Date(2026, time.December, 30, 0, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	if len(index.Plugins) != 2 {
		t.Fatalf("plugins holds %d releases, want 2 (protocols 1.0 and 1.1)", len(index.Plugins))
	}
	for i, version := range []string{"1.0.0", "1.1.0"} {
		if !bytes.Equal(index.Plugins[i], raw[version]) {
			t.Errorf("plugins[%d] changed release %s", i, version)
		}
	}
	for _, slot := range slots[2:] {
		listed := index.ProtocolReleases[slot.protocol]
		if len(listed) != 1 {
			t.Fatalf("protocolReleases[%q] has %d releases, want 1", slot.protocol, len(listed))
		}
		if !bytes.Equal(listed[0], raw[slot.version]) {
			t.Errorf("protocolReleases[%q] changed release %s", slot.protocol, slot.version)
		}
		var fields struct {
			Name     string `json:"name"`
			Version  string `json:"version"`
			Protocol string `json:"protocol"`
		}
		if err := json.Unmarshal(listed[0], &fields); err != nil {
			t.Fatal(err)
		}
		if fields.Name != "quill" || fields.Version != slot.version || fields.Protocol != slot.protocol {
			t.Errorf("protocolReleases[%q] = %+v, want %s", slot.protocol, fields, slot.version)
		}
	}
	var decoded struct {
		Plugins          []json.RawMessage            `json:"plugins"`
		ProtocolReleases map[string][]json.RawMessage `json:"protocolReleases"`
	}
	if err := json.Unmarshal(directoryBytes(t, index), &decoded); err != nil {
		t.Fatalf("decode directory: %v", err)
	}
	for _, protocol := range []string{"1.2", "1.3", "1.4", "1.5", "1.6"} {
		if len(decoded.ProtocolReleases[protocol]) != 1 {
			t.Errorf("decoded protocolReleases[%q] has %d releases, want 1", protocol, len(decoded.ProtocolReleases[protocol]))
		}
	}
}

// P3: fetch-core keeps two versions of one app from two core tags and lists both.
func TestFetchCoreKeepsMultipleCoreVersions(t *testing.T) {
	view, err := os.ReadFile("testdata/peeknote-main.html")
	if err != nil {
		t.Fatal(err)
	}
	type coreBuild struct {
		tag, version, protocol string
		manifest, mcp          []byte
	}
	builds := []coreBuild{
		{"v0.55.0", "1.0.0", "1.5",
			protocol15Fixture(t, "action-insights", "plugin"), protocol15Fixture(t, "action-insights", "mcp")},
		{"v0.56.0-rc1", "1.1.0", "1.6",
			protocol16Fixture(t, "action-insights", "plugin"), protocol16Fixture(t, "action-insights", "mcp")},
	}
	assets := make(map[string][]byte)
	for _, build := range builds {
		pkg := protocol16Package(t, "action-insights", build.manifest, build.mcp, view)
		release := protocol16ReleaseJSON(t, "action-insights", build.version, build.protocol,
			"official", "", "", build.manifest, pkg)
		filename := "action-insights-" + build.version + ".zip"
		base := "/lumenlanai/kite/releases/download/" + build.tag + "/"
		assets[base+"action-insights-release.json"] = release
		assets[base+filename] = pkg
		info, err := json.Marshal(coreReleaseInfo{
			TagName:    build.tag,
			Prerelease: strings.Contains(build.tag, "-rc"),
			Assets:     []coreAsset{{Name: "action-insights-release.json"}, {Name: filename}},
		})
		if err != nil {
			t.Fatal(err)
		}
		assets["/repos/lumenlanai/kite/releases/tags/"+build.tag] = info
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		body, ok := assets[req.URL.Path]
		if !ok {
			t.Errorf("unexpected request: %s", req.URL.Path)
			http.NotFound(w, req)
			return
		}
		w.Write(body)
	}))
	defer server.Close()
	fetcher := newPackageFetcher(server.URL)

	root, _ := fixture(t)
	writeFixture(t, filepath.Join(root, "core-apps.json"), []byte(`[
		{"name": "action-insights", "coreTag": "v0.55.0"},
		{"name": "action-insights", "coreTag": "v0.56.0-rc1"}
	]`))
	for range 2 { // fetching the same list again changes nothing
		if err := fetcher.fetchCore(root); err != nil {
			t.Fatalf("fetch-core: %v", err)
		}
	}
	releases, builtins, err := loadSources(root)
	if err != nil {
		t.Fatalf("verify: %v", err)
	}
	if len(releases) != 2 || len(builtins) != 0 {
		t.Fatalf("sources = %d releases, %d builtins, want 2 and 0", len(releases), len(builtins))
	}
	byVersion := make(map[string]releaseSource, len(releases))
	for _, release := range releases {
		if release.Name != "action-insights" || release.Source != "builtin" || release.Origin != originCoreRelease {
			t.Fatalf("unexpected release source: %s", release.JSON)
		}
		byVersion[release.Version] = release
	}
	for _, build := range builds {
		release, ok := byVersion[build.version]
		if !ok {
			t.Fatalf("version %s is missing from releases/", build.version)
		}
		if release.Protocol != build.protocol || release.CoreTag != build.tag {
			t.Errorf("release %s = protocol %s coreTag %s, want %s %s",
				build.version, release.Protocol, release.CoreTag, build.protocol, build.tag)
		}
	}
	if err := fetcher.checkPackages(releases, true); err != nil {
		t.Fatalf("check-packages: %v", err)
	}
	index, err := buildIndex(root, "", "", time.Date(2026, time.December, 30, 0, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	if len(index.Plugins) != 0 {
		t.Fatalf("plugins holds %d releases, want 0", len(index.Plugins))
	}
	for _, build := range builds {
		listed := index.ProtocolReleases[build.protocol]
		if len(listed) != 1 {
			t.Fatalf("protocolReleases[%q] has %d releases, want 1", build.protocol, len(listed))
		}
		var got struct {
			Name     string `json:"name"`
			Version  string `json:"version"`
			Protocol string `json:"protocol"`
			Source   string `json:"source"`
			Origin   string `json:"origin"`
			CoreTag  string `json:"coreTag"`
		}
		if err := json.Unmarshal(listed[0], &got); err != nil {
			t.Fatal(err)
		}
		if got.Name != "action-insights" || got.Version != build.version || got.Protocol != build.protocol ||
			got.Source != "builtin" || got.Origin != originCoreRelease || got.CoreTag != build.tag {
			t.Errorf("protocolReleases[%q] = %+v, want action-insights %s from %s",
				build.protocol, got, build.version, build.tag)
		}
	}
	previous := filepath.Join(t.TempDir(), "previous.json")
	if err := writeJSON(previous, index); err != nil {
		t.Fatal(err)
	}
	if err := checkImmutable(root, previous); err != nil {
		t.Fatalf("check-immutable: %v", err)
	}
}

// P4: core-apps.json accepts release candidate tags, rejects invalid suffixes and duplicate pairs.
func TestCoreAppEntries(t *testing.T) {
	valid := []struct {
		name      string
		apps      string
		wantNames []string
	}{
		{
			name:      "one app on two core tags",
			apps:      `[{"name":"action-insights","coreTag":"v0.55.0"},{"name":"action-insights","coreTag":"v0.56.0-rc1"}]`,
			wantNames: []string{"action-insights"},
		},
		{
			name:      "official release tag",
			apps:      `[{"name":"ops","coreTag":"v0.56.0"}]`,
			wantNames: []string{"ops"},
		},
		{
			name:      "release candidate tag",
			apps:      `[{"name":"ops","coreTag":"v0.56.0-rc12"}]`,
			wantNames: []string{"ops"},
		},
		{
			name:      "unique names keep order",
			apps:      `[{"name":"action-insights","coreTag":"v0.55.0"},{"name":"ops","coreTag":"v0.56.0-rc1"},{"name":"action-insights","coreTag":"v0.56.0-rc1"}]`,
			wantNames: []string{"action-insights", "ops"},
		},
	}
	for _, tc := range valid {
		t.Run(tc.name, func(t *testing.T) {
			root, _ := fixture(t)
			writeFixture(t, filepath.Join(root, "core-apps.json"), []byte(tc.apps))
			apps, err := coreApps(root)
			if err != nil {
				t.Fatalf("coreApps: %v", err)
			}
			if got := coreAppNames(apps); !slices.Equal(got, tc.wantNames) {
				t.Fatalf("coreAppNames = %v, want %v", got, tc.wantNames)
			}
		})
	}
	invalid := []struct {
		name      string
		apps      string
		wantError string
	}{
		{name: "alpha suffix", apps: `[{"name":"ops","coreTag":"v0.56.0-alpha"}]`, wantError: "invalid core release tag"},
		{name: "rc zero", apps: `[{"name":"ops","coreTag":"v0.56.0-rc0"}]`, wantError: "invalid core release tag"},
		{name: "rc leading zero", apps: `[{"name":"ops","coreTag":"v0.56.0-rc01"}]`, wantError: "invalid core release tag"},
		{name: "rc missing number", apps: `[{"name":"ops","coreTag":"v0.56.0-rc"}]`, wantError: "invalid core release tag"},
		{name: "rc uppercase", apps: `[{"name":"ops","coreTag":"v0.56.0-RC1"}]`, wantError: "invalid core release tag"},
		{name: "rc with build metadata", apps: `[{"name":"ops","coreTag":"v0.56.0-rc1+build"}]`, wantError: "invalid core release tag"},
		{name: "rc dot suffix", apps: `[{"name":"ops","coreTag":"v0.56.0-rc1.1"}]`, wantError: "invalid core release tag"},
		{
			name:      "duplicate name and tag",
			apps:      `[{"name":"ops","coreTag":"v0.56.0"},{"name":"ops","coreTag":"v0.56.0"}]`,
			wantError: "duplicate entry",
		},
		{
			name:      "duplicate name and candidate tag",
			apps:      `[{"name":"action-insights","coreTag":"v0.56.0-rc1"},{"name":"action-insights","coreTag":"v0.56.0-rc1"}]`,
			wantError: "duplicate entry",
		},
	}
	for _, tc := range invalid {
		t.Run(tc.name, func(t *testing.T) {
			root, _ := fixture(t)
			writeFixture(t, filepath.Join(root, "core-apps.json"), []byte(tc.apps))
			if _, err := coreApps(root); err == nil || !strings.Contains(err.Error(), tc.wantError) {
				t.Fatalf("coreApps error = %v, want %q", err, tc.wantError)
			}
			if _, _, err := loadSources(root); err == nil || !strings.Contains(err.Error(), tc.wantError) {
				t.Fatalf("verify error = %v, want %q", err, tc.wantError)
			}
		})
	}
}

func TestFetchCoreRejectsSameVersionFromDifferentTags(t *testing.T) {
	view, err := os.ReadFile("testdata/peeknote-main.html")
	if err != nil {
		t.Fatal(err)
	}
	manifestJSON := protocol16Fixture(t, "action-insights", "plugin")
	mcp := protocol16Fixture(t, "action-insights", "mcp")
	packageWith := func(marker string) []byte {
		entries := map[string][]byte{"plugin.json": manifestJSON, "mcp.json": mcp, "build": []byte(marker)}
		for _, file := range protocol15ViewFiles(t, manifestJSON) {
			entries[file] = view
		}
		entries["skills/action-insights/SKILL.md"] = []byte("# Guide\n")
		return fixtureZIP(t, entries)
	}
	assets := make(map[string][]byte)
	add := func(tag string, pkg []byte) {
		release := protocol16ReleaseJSON(t, "action-insights", "1.1.0", "1.6",
			"official", "", "", manifestJSON, pkg)
		base := "/lumenlanai/kite/releases/download/" + tag + "/"
		filename := "action-insights-1.1.0.zip"
		assets[base+"action-insights-release.json"] = release
		assets[base+filename] = pkg
		info, err := json.Marshal(coreReleaseInfo{
			TagName:    tag,
			Prerelease: strings.Contains(tag, "-rc"),
			Assets:     []coreAsset{{Name: "action-insights-release.json"}, {Name: filename}},
		})
		if err != nil {
			t.Fatal(err)
		}
		assets["/repos/lumenlanai/kite/releases/tags/"+tag] = info
	}
	add("v0.55.0", packageWith("first"))
	add("v0.56.0-rc1", packageWith("second"))
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		body, ok := assets[req.URL.Path]
		if !ok {
			http.NotFound(w, req)
			return
		}
		w.Write(body)
	}))
	defer server.Close()
	fetcher := newPackageFetcher(server.URL)

	t.Run("rejected before writing anything", func(t *testing.T) {
		root, _ := fixture(t)
		writeFixture(t, filepath.Join(root, "core-apps.json"), []byte(`[
			{"name": "action-insights", "coreTag": "v0.55.0"},
			{"name": "action-insights", "coreTag": "v0.56.0-rc1"}
		]`))
		if err := fetcher.fetchCore(root); err == nil || !strings.Contains(err.Error(), "immutable") {
			t.Fatalf("fetch-core error = %v, want immutability rejection", err)
		}
		if _, err := os.Stat(filepath.Join(root, "releases", "action-insights")); !os.IsNotExist(err) {
			t.Fatalf("rejected fetch left an entry behind: %v", err)
		}
	})

	t.Run("rejected when the published entry already exists", func(t *testing.T) {
		root, _ := fixture(t)
		writeFixture(t, filepath.Join(root, "core-apps.json"),
			[]byte(`[{"name":"action-insights","coreTag":"v0.55.0"}]`))
		if err := fetcher.fetchCore(root); err != nil {
			t.Fatalf("initial fetch-core: %v", err)
		}
		writeFixture(t, filepath.Join(root, "core-apps.json"), []byte(`[
			{"name": "action-insights", "coreTag": "v0.55.0"},
			{"name": "action-insights", "coreTag": "v0.56.0-rc1"}
		]`))
		if err := fetcher.fetchCore(root); err == nil || !strings.Contains(err.Error(), "immutable") {
			t.Fatalf("fetch-core error = %v, want immutability rejection", err)
		}
	})
}
