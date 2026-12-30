package main

import (
	"bytes"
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

	// Without a 1.2 release the directory is byte for byte what it was before protocolReleases.
	manifest := sha256.Sum256([]byte(`{"name":"quill","version":"1.0.0","extensions":{"com.lumenlan.kite":{"protocol":"1.0","toolPrefix":"quill"}}}`))
	release := func(version, protocol string) string {
		return `{"name":"quill","version":"` + version + `","protocol":"` + protocol + `","source":"official","manifestSha256":"%x",` +
			`"artifacts":[{"platform":"linux-amd64","url":"https://plugins.lumenlan.com/v1/packages/quill/` + version + `/quill.zip",` +
			`"sha256":"0000000000000000000000000000000000000000000000000000000000000001"}]}`
	}
	const tail = `"builtin":[],"revoked":[],"reserved":[{"name":"quill","toolPrefix":"quill"},{"name":"vellum","toolPrefix":"vellum"}]}`
	old := `{"generatedAt":"2026-01-01T00:00:01Z","plugins":[` + fmt.Sprintf(release("1.0.0", "1.0"), manifest) + `],` + tail
	if got, want := directoryBytes(t, index), indented(t, old); !bytes.Equal(got, want) {
		t.Fatalf("directory = %s, want %s", got, want)
	}

	// A 1.2 release is listed only under protocolReleases, where cores up to 0.51 do not look.
	newer := addRelease(t, root, "1.2.0")
	changeReleaseProtocol(t, newer, "1.2")
	index, err = buildIndex(root, previous, previous+".sig", publishedAt.Add(time.Second))
	if err != nil {
		t.Fatal(err)
	}
	newerManifest := sha256.Sum256([]byte(`{"name":"quill","version":"1.2.0","extensions":{"com.lumenlan.kite":{"protocol":"1.2","toolPrefix":"quill"}}}`))
	both := strings.Replace(old, `"builtin"`, `"protocolReleases":{"1.2":[`+fmt.Sprintf(release("1.2.0", "1.2"), newerManifest)+`]},"builtin"`, 1)
	if got, want := directoryBytes(t, index), indented(t, both); !bytes.Equal(got, want) {
		t.Fatalf("directory = %s, want %s", got, want)
	}

	// Once published, the 1.2 release is as immutable as any other, and it cannot be listed twice.
	published := filepath.Join(root, "published.json")
	if err := writeJSON(published, index); err != nil {
		t.Fatal(err)
	}
	if err := checkImmutable(root, published); err != nil {
		t.Fatal(err)
	}
	changeReleaseProtocol(t, newer, "1.1")
	if err := checkImmutable(root, published); err == nil || !strings.Contains(err.Error(), "quill/1.2.0: manifestSha256, protocol") {
		t.Fatalf("check-immutable = %v, want the changed manifestSha256 and protocol of quill/1.2.0", err)
	}
	index.Plugins = append(index.Plugins, index.ProtocolReleases["1.2"][0])
	if err := writeJSON(published, index); err != nil {
		t.Fatal(err)
	}
	if _, err := readPublished(published); err == nil || !strings.Contains(err.Error(), `duplicate published release "quill/1.2.0"`) {
		t.Fatalf("read a release listed twice = %v, want a conflict", err)
	}
}

func directoryBytes(t *testing.T, index directory) []byte {
	t.Helper()
	path := filepath.Join(t.TempDir(), "index.json")
	if err := writeJSON(path, index); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func indented(t *testing.T, compact string) []byte {
	t.Helper()
	var out bytes.Buffer
	if err := json.Indent(&out, []byte(compact), "", "  "); err != nil {
		t.Fatal(err)
	}
	out.WriteByte('\n')
	return out.Bytes()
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
	writeFixture(t, filepath.Join(root, "core-apps.json"), []byte(`[{"name":"ops","coreTag":"v0.51.0"}]`))
	return root, private
}

func addRelease(t *testing.T, root, version string, artifacts ...artifact) string {
	t.Helper()
	dir := filepath.Join(root, "releases", "quill", version)
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	manifest := fmt.Appendf(nil, `{"name":"quill","version":%q,"extensions":{"com.lumenlan.kite":{"protocol":"1.0","toolPrefix":"quill"}}}`, version)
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

func changeReleaseProtocol(t *testing.T, dir, protocol string) {
	t.Helper()
	manifestPath := filepath.Join(dir, "plugin.json")
	manifest, err := os.ReadFile(manifestPath)
	if err != nil {
		t.Fatal(err)
	}
	current, err := readManifestProtocol(manifest)
	if err != nil {
		t.Fatal(err)
	}
	if current == protocol {
		return
	}
	changedManifest := bytes.Replace(manifest, []byte(`"protocol":"`+current+`"`), []byte(`"protocol":"`+protocol+`"`), 1)
	if bytes.Equal(changedManifest, manifest) {
		t.Fatal("protocol change did not apply to plugin.json")
	}
	writeFixture(t, manifestPath, changedManifest)
	releasePath := filepath.Join(dir, "release.json")
	release, err := os.ReadFile(releasePath)
	if err != nil {
		t.Fatal(err)
	}
	oldDigest := fmt.Sprintf("%x", sha256.Sum256(manifest))
	newDigest := fmt.Sprintf("%x", sha256.Sum256(changedManifest))
	changedRelease := bytes.Replace(release, []byte(`"protocol":"`+current+`"`), []byte(`"protocol":"`+protocol+`"`), 1)
	changedRelease = bytes.Replace(changedRelease, []byte(oldDigest), []byte(newDigest), 1)
	if bytes.Equal(changedRelease, release) {
		t.Fatal("protocol change did not apply to release.json")
	}
	writeFixture(t, releasePath, changedRelease)
}

func writeFixture(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.WriteFile(path, data, 0644); err != nil {
		t.Fatal(err)
	}
}
