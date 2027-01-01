package main

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"testing/fstest"
	"time"

	"github.com/lumenlanai/kite/pluginsdk/manifest"
)

// publishPackage registers the release a package describes and serves it from the returned
// GitHub release path.
func publishPackage(t *testing.T, root string, served fstest.MapFS, entries map[string][]byte, extra string) string {
	t.Helper()
	plugin := entries["plugin.json"]
	var id releaseID
	if err := json.Unmarshal(plugin, &id); err != nil {
		t.Fatal(err)
	}
	protocol, err := readManifestProtocol(plugin)
	if err != nil {
		t.Fatal(err)
	}
	body, filename := fixtureZIP(t, entries), id.Name+".zip"
	path := "lumenlanai/kite-plugin-" + id.Name + "/releases/download/v" + id.Version + "/" + filename
	served[path] = &fstest.MapFile{Data: body}
	dir := filepath.Join(root, "releases", id.Name, id.Version)
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	writeFixture(t, filepath.Join(dir, "plugin.json"), plugin)
	writeFixture(t, filepath.Join(dir, "release.json"), fmt.Appendf(nil,
		`{"name":%q,"version":%q,"protocol":%q,"source":"official","manifestSha256":"%x","artifacts":[{"platform":"any","url":"https://plugins.lumenlan.com/v1/packages/%s/%s/%s","sha256":"%x"}]%s}`,
		id.Name, id.Version, protocol, sha256.Sum256(plugin), id.Name, id.Version, filename, sha256.Sum256(body), extra))
	return path
}

func writeBuiltIndex(t *testing.T, root string) string {
	t.Helper()
	index, err := buildIndex(root, "", "", time.Date(2026, time.December, 29, 0, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "index.json")
	writeFixture(t, path, directoryBytes(t, index))
	return path
}

func packagedFetcher(t *testing.T, served fstest.MapFS) packageFetcher {
	t.Helper()
	server := httptest.NewServer(http.FileServerFS(served))
	t.Cleanup(server.Close)
	return newPackageFetcher(server.URL)
}

func TestSummarizeDirectory(t *testing.T) {
	const (
		notes = `{"$schema":"https://agent-plugins.org/schemas/1.0.0/plugin.schema.json","name":"jotter","version":"1.2.0","description":"Keep short notes",
			"extensions":{"com.lumenlan.kite":{"protocol":"1.1","toolPrefix":"jotter","displayName":{"zh":"便签","en":"Jotter"},"category":"product","tools":{}}}}`
		ops = `{"$schema":"https://agent-plugins.org/schemas/1.0.0/plugin.schema.json","name":"nimbus","version":"2.1.0","description":"Nimbus services",
			"extensions":{"com.lumenlan.kite":{"protocol":"1.3","toolPrefix":"nimbus","displayName":{"zh":"云朵","en":"Nimbus"},
			"description":{"zh":"查看云朵上的服务","en":"See services on Nimbus"},"category":"ops","tools":{},
			"connect":{"site":{"id":"nimbus","name":{"zh":"云朵","en":"Nimbus"}},"methods":[{"id":"token","type":"secret","label":{"zh":"令牌","en":"Token"},
			"credentialType":"token","fields":[{"key":"token","vaultField":"token","label":{"zh":"令牌","en":"Token"},"secret":true}],"delivery":{"mode":"handoff"}}]}}}}}`
		opsMCP = `{"$schema":"https://agent-plugins.org/schemas/1.0.0/mcp.schema.json","mcpServers":{"nimbus":{"type":"streamable-http","url":"https://mcp.nimbus.example/mcp"}}}`
		icon   = `<svg xmlns="http://www.w3.org/2000/svg"><rect width="16" height="16"/></svg>`
		guide  = "# Nimbus\n\nUse <list> & read.\n"
	)
	office := protocol15Fixture(t, "office-preview", "plugin")
	officeMCP := protocol15Fixture(t, "office-preview", "mcp")
	root, _ := fixture(t)
	served := fstest.MapFS{}
	publishPackage(t, root, served, map[string][]byte{"plugin.json": []byte(notes), "mcp.json": []byte(emptyMCPJSON)}, "")
	publishPackage(t, root, served, map[string][]byte{"plugin.json": []byte(ops), "mcp.json": []byte(opsMCP),
		"skills/nimbus/SKILL.md": []byte(guide), "assets/icon.svg": []byte(icon)}, "")
	officePath := publishPackage(t, root, served, map[string][]byte{"plugin.json": office, "mcp.json": officeMCP,
		"skills/office-preview/SKILL.md": []byte("# Guide\n")}, `,"app":true,"fileExtensions":[".docx",".pptx",".xlsx"]`)
	indexPath := writeBuiltIndex(t, root)
	fetcher, out := packagedFetcher(t, served), t.TempDir()
	if err := fetcher.summarize(root, indexPath, out); err != nil {
		t.Fatal(err)
	}
	index, err := readJSON[directory](indexPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := checkImmutable(root, indexPath); err != nil || len(index.Plugins) != 1 || len(index.ProtocolReleases) != 2 {
		t.Fatalf("release entries = %s, %v", index.releases(), err)
	}
	readContent := func(kind, name, digest string) []byte {
		t.Helper()
		data, err := os.ReadFile(filepath.Join(out, "v1", kind, name))
		if err != nil {
			t.Fatal(err)
		}
		if got := fmt.Sprintf("%x", sha256.Sum256(data)); got != digest {
			t.Fatalf("%s/%s holds %s", kind, name, got)
		}
		return data
	}
	details := []manifest.Detail{
		{Plugin: notes, MCP: emptyMCPJSON},
		{Plugin: ops, MCP: opsMCP, Skill: guide},
		{Plugin: string(office), MCP: string(officeMCP), Skill: "# Guide\n"},
	}
	if len(index.Summaries) != len(details) {
		t.Fatalf("summaries = %+v", index.Summaries)
	}
	for i, want := range details {
		digest := index.Summaries[i].DetailSHA256
		var got manifest.Detail
		if err := json.Unmarshal(readContent("details", digest+".json", digest), &got); err != nil || got != want {
			t.Fatalf("detail %d = %+v, %v", i, got, err)
		}
		index.Summaries[i].DetailSHA256 = ""
	}
	iconSHA := fmt.Sprintf("%x", sha256.Sum256([]byte(icon)))
	readContent("icons", iconSHA, iconSHA)
	want := []manifest.Summary{
		{Name: "jotter", Version: "1.2.0", Category: "product",
			DisplayName: manifest.LocalText{ZH: "便签", EN: "Jotter"},
			Description: manifest.LocalText{ZH: "Keep short notes", EN: "Keep short notes"}},
		{Name: "nimbus", Version: "2.1.0", Category: "ops", Connects: true, OpsSource: "official",
			DisplayName: manifest.LocalText{ZH: "云朵", EN: "Nimbus"},
			Description: manifest.LocalText{ZH: "查看云朵上的服务", EN: "See services on Nimbus"},
			Icon:        &manifest.IconRef{SHA256: iconSHA, Type: "image/svg+xml"}},
		{Name: "office-preview", Version: "1.0.0", Category: "other", App: true,
			DisplayName:    manifest.LocalText{ZH: "文档预览", EN: "Document Preview"},
			Description:    manifest.LocalText{ZH: "预览与提取常见办公文档（Word、Excel、PowerPoint）", EN: "Preview and extract text from Word, Excel, and PowerPoint files"},
			FileExtensions: []string{".docx", ".pptx", ".xlsx"}},
	}
	if !reflect.DeepEqual(index.Summaries, want) {
		t.Fatalf("summaries = %+v, want %+v", index.Summaries, want)
	}

	// One package that cannot be fetched stops the run before anything is written.
	delete(served, officePath)
	indexPath, out = writeBuiltIndex(t, root), t.TempDir()
	if err := fetcher.summarize(root, indexPath, out); err == nil {
		t.Fatal("summarize succeeded without a package")
	}
	index, err = readJSON[directory](indexPath)
	if written, _ := os.ReadDir(out); err != nil || index.Summaries != nil || len(written) != 0 {
		t.Fatalf("failed summarize wrote %d entries and summaries %+v, %v", len(written), index.Summaries, err)
	}
}
