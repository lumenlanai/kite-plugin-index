package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestBuildKeepsPreviousReserved(t *testing.T) {
	root, key := fixture(t)
	addRelease(t, root, "1.0.0")
	previous := filepath.Join(root, "previous.json")
	writeFixture(t, previous, []byte(`{"generatedAt":"2026-01-01T00:00:00Z","reserved":[{"name":"vellum","toolPrefix":"vellum"}]}`))
	signFixture(t, previous, key, "fixture")
	publishedAt := time.Date(2026, time.January, 1, 0, 0, 0, 0, time.UTC)
	_, err := buildIndex(root, previous, previous+".sig", publishedAt)
	if err == nil || !strings.Contains(err.Error(), "generatedAt 2026-01-01T00:00:00Z must be later than previous generatedAt 2026-01-01T00:00:00Z") {
		t.Fatalf("build with equal timestamps: got %v, want rollback error with both times", err)
	}
	index, err := buildIndex(root, previous, previous+".sig", publishedAt.Add(time.Second))
	if err != nil {
		t.Fatal(err)
	}
	if got := index.GeneratedAt.Format(time.RFC3339); got != "2026-01-01T00:00:01Z" {
		t.Fatalf("generatedAt = %s, want 2026-01-01T00:00:01Z", got)
	}

	// Removing the union with the previous directory loses vellum.
	want := []reservedName{{Name: "quill", ToolPrefix: "quill"}, {Name: "vellum", ToolPrefix: "vellum"}}
	if !slices.Equal(index.Reserved, want) || len(index.Plugins) != 1 {
		t.Fatalf("reserved = %+v, plugins = %d, want %+v and one plugin", index.Reserved, len(index.Plugins), want)
	}
}

func TestCheckReservedRejectsRemoval(t *testing.T) {
	previous := []reservedName{{Name: "quill", ToolPrefix: "quill"}, {Name: "vellum", ToolPrefix: "vellum"}}
	err := checkReserved(previous, previous[:1])
	// Skipping the comparison suppresses the missing pair.
	if err == nil || !strings.Contains(err.Error(), "vellum/vellum") {
		t.Fatalf("checkReserved error = %v, want missing vellum/vellum", err)
	}
}

func TestVerifyRejectsUnknownKeyID(t *testing.T) {
	root, key := fixture(t)
	dir := addRelease(t, root, "1.0.0")
	path := filepath.Join(root, "previous.json")
	writeFixture(t, path, []byte(`{"generatedAt":"2026-01-01T00:00:00Z","reserved":[]}`))
	signFixture(t, path, key, "unknown")
	// Trying every key would accept the bytes signed with the fixture key.
	_, err := buildIndex(root, path, path+".sig", time.Now())
	if err == nil || !strings.Contains(err.Error(), `unknown keyId "unknown"`) {
		t.Fatalf("build --prev error = %v, want unknown keyId", err)
	}
	nested := filepath.Join(dir, "nested")
	if err := os.Mkdir(nested, 0755); err != nil {
		t.Fatal(err)
	}
	writeFixture(t, filepath.Join(nested, "old.sig"), []byte("unexpected signature"))
	_, _, err = loadSources(root)
	if err == nil || !strings.Contains(err.Error(), "签名只在发版时生成") {
		t.Fatalf("verify error = %v, want rejection of a source signature", err)
	}
}

func TestVerifyRejectsChangedManifest(t *testing.T) {
	root, _ := fixture(t)
	dir := addRelease(t, root, "1.0.0")
	path := filepath.Join(dir, "plugin.json")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	writeFixture(t, path, append(data, '\n'))
	// The altered file is still valid JSON and fails only the digest check.
	_, _, err = loadSources(root)
	if err == nil || !strings.Contains(err.Error(), "does not match manifestSha256") {
		t.Fatalf("verify error = %v, want manifestSha256 mismatch", err)
	}
}

func fixture(t *testing.T) (string, ed25519.PrivateKey) {
	t.Helper()
	root := t.TempDir()
	for _, dir := range []string{"releases", "builtin", "keys"} {
		if err := os.Mkdir(filepath.Join(root, dir), 0755); err != nil {
			t.Fatal(err)
		}
	}
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { clear(private) })
	keyDoc := fmt.Sprintf(`{"keyId":"fixture","publicKey":%q}`, base64.StdEncoding.EncodeToString(public))
	writeFixture(t, filepath.Join(root, "keys", "fixture.json"), []byte(keyDoc))
	writeFixture(t, filepath.Join(root, "revoked.json"), []byte("[]"))
	return root, private
}

func addRelease(t *testing.T, root, version string, artifacts ...artifact) string {
	t.Helper()
	dir := filepath.Join(root, "releases", "quill", version)
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	manifest := fmt.Appendf(nil, `{"name":"quill","version":%q,"extensions":{"com.lumenlan.kite":{"toolPrefix":"quill"}}}`, version)
	writeFixture(t, filepath.Join(dir, "plugin.json"), manifest)
	if len(artifacts) == 0 {
		artifacts = []artifact{{
			Platform: "linux-amd64",
			URL:      "https://plugins.lumenlan.com/v1/packages/quill/" + version + "/quill.zip",
			SHA256:   fmt.Sprintf("%064x", 1),
		}}
	}
	data, err := json.Marshal(artifacts)
	if err != nil {
		t.Fatal(err)
	}
	release := fmt.Appendf(nil, `{"name":"quill","version":%q,"protocol":"1.0","source":"official",
		"manifestSha256":"%x","artifacts":%s}`, version, sha256.Sum256(manifest), data)
	writeFixture(t, filepath.Join(dir, "release.json"), release)
	return dir
}

func signFixture(t *testing.T, path string, key ed25519.PrivateKey, keyID string) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := writeJSON(path+".sig", signature{KeyID: keyID, Sig: base64.StdEncoding.EncodeToString(ed25519.Sign(key, data))}); err != nil {
		t.Fatal(err)
	}
}

func writeFixture(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.WriteFile(path, data, 0644); err != nil {
		t.Fatal(err)
	}
}
