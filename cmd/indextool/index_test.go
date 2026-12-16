package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestBuildKeepsPreviousReserved(t *testing.T) {
	root, key := fixture(t)
	addRelease(t, root, key)
	previous := filepath.Join(root, "previous.json")
	writeFixture(t, previous, []byte(`{"reserved":[{"name":"vellum","toolPrefix":"vellum"}]}`))
	signFixture(t, previous, key, "fixture")
	index, err := buildIndex(root, previous, previous+".sig")
	if err != nil {
		t.Fatal(err)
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
	dir := addRelease(t, root, key)
	path := filepath.Join(dir, "release.json")
	signFixture(t, path, key, "unknown")
	// Trying every key would accept the bytes signed with the fixture key.
	_, _, err := loadSources(root)
	if err == nil || !strings.Contains(err.Error(), `unknown keyId "unknown"`) {
		t.Fatalf("verify error = %v, want unknown keyId", err)
	}
}

func TestVerifyRejectsChangedManifest(t *testing.T) {
	root, key := fixture(t)
	dir := addRelease(t, root, key)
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

func addRelease(t *testing.T, root string, key ed25519.PrivateKey) string {
	t.Helper()
	dir := filepath.Join(root, "releases", "quill", "1.0.0")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	manifest := []byte(`{"name":"quill","version":"1.0.0","extensions":{"com.lumenlan.kite":{"toolPrefix":"quill"}}}`)
	writeFixture(t, filepath.Join(dir, "plugin.json"), manifest)
	release := fmt.Sprintf(`{"name":"quill","version":"1.0.0","protocol":"1.0","source":"official",
		"manifestSha256":"%x","artifacts":[{"platform":"linux-amd64",
		"url":"https://plugins.lumenlan.com/v1/packages/quill/1.0.0/quill.zip","sha256":"%064x"}]}`, sha256.Sum256(manifest), 1)
	path := filepath.Join(dir, "release.json")
	writeFixture(t, path, []byte(release))
	signFixture(t, path, key, "fixture")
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
