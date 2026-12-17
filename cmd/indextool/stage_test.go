package main

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestStageAndSign(t *testing.T) {
	root, key := fixture(t)
	read := func(path string) []byte {
		t.Helper()
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	oldDir := addRelease(t, root, "1.0.0")
	oldRelease := filepath.Join(oldDir, "release.json")
	oldBody := read(oldRelease)
	prev := filepath.Join(root, "previous.json")
	if err := writeJSON(prev, directory{Plugins: []json.RawMessage{oldBody}}); err != nil {
		t.Fatal(err)
	}
	body := fixtureZIP(t, map[string][]byte{"readme.txt": []byte("sample package")})
	digest := fmt.Sprintf("%x", sha256.Sum256(body))
	newArtifact := artifact{
		Platform: "linux-amd64",
		URL:      "https://plugins.lumenlan.com/v1/packages/quill/1.1.0/quill.zip",
		SHA256:   digest,
	}
	newDir := addRelease(t, root, "1.1.0", newArtifact)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		switch req.URL.Path {
		case "/lumenlanai/kite-plugin-quill/releases/download/v1.1.0/quill.zip",
			"/lumenlanai/kite-plugin-quill/releases/download/v1.2.0/bad.zip":
			w.Write(body)
		default:
			t.Errorf("unexpected package request: %s", req.URL.Path)
			http.NotFound(w, req)
		}
	}))
	defer server.Close()

	fetcher := newPackageFetcher(server.URL)
	out := t.TempDir()
	if err := fetcher.stage(root, prev, out); err != nil {
		t.Fatal(err)
	}
	packages := filepath.Join(out, "v1", "packages", "quill")
	staged := filepath.Join(packages, "1.1.0")
	if got := read(filepath.Join(staged, "quill.zip")); !bytes.Equal(got, body) {
		t.Fatal("staged package bytes differ from the GitHub package")
	}
	for _, file := range []string{"release.json", "plugin.json"} {
		if !bytes.Equal(read(filepath.Join(staged, file)), read(filepath.Join(newDir, file))) {
			t.Errorf("staged %s differs from the source bytes", file)
		}
	}
	if _, err := os.Stat(filepath.Join(packages, "1.0.0")); !os.IsNotExist(err) {
		t.Fatalf("stage should skip the published version: stat error = %v", err)
	}

	badDir := addRelease(t, root, "1.2.0", artifact{
		Platform: "linux-amd64",
		URL:      "https://plugins.lumenlan.com/v1/packages/quill/1.2.0/bad.zip",
		SHA256:   strings.Repeat("0", 64),
	})
	failed := t.TempDir()
	if err := fetcher.stage(root, prev, failed); err == nil || !strings.Contains(err.Error(), "sha256 does not match") {
		t.Fatalf("stage corrupt package: got %v, want sha256 mismatch", err)
	}
	if _, err := os.Stat(filepath.Join(failed, "v1")); !os.IsNotExist(err) {
		t.Fatalf("failed stage exposed partial output: stat error = %v", err)
	}
	if err := os.RemoveAll(badDir); err != nil {
		t.Fatal(err)
	}

	setKey := func(private ed25519.PrivateKey) {
		t.Helper()
		raw, err := x509.MarshalPKCS8PrivateKey(private)
		if err != nil {
			t.Fatal(err)
		}
		defer clear(raw)
		t.Setenv("PLUGIN_SIGNING_KEY", string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: raw})))
	}
	t.Setenv("PLUGIN_SIGNING_KEY_ID", "fixture")
	setKey(key)
	index := filepath.Join(root, "index.json")
	newRelease := filepath.Join(newDir, "release.json")
	if err := writeJSON(index, directory{Plugins: []json.RawMessage{oldBody, read(newRelease)}}); err != nil {
		t.Fatal(err)
	}
	if err := signIndex(root, out); err != nil {
		t.Fatal(err)
	}
	signatures := map[string]string{
		filepath.Join(packages, "1.0.0", "release.json.sig"): oldRelease,
		filepath.Join(packages, "1.1.0", "release.json.sig"): newRelease,
		index + ".sig": index,
	}
	first := make(map[string][]byte)
	for sig, source := range signatures {
		if _, err := readSigned(root, source, sig); err != nil {
			t.Fatalf("verify %s: %v", sig, err)
		}
		first[sig] = read(sig)
	}
	if err := signIndex(root, out); err != nil {
		t.Fatal(err)
	}
	for sig, data := range first {
		if !bytes.Equal(read(sig), data) {
			t.Errorf("%s changed when signed again with the same key", sig)
		}
	}
	_, other, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	defer clear(other)
	setKey(other)
	if err := signIndex(root, out); err == nil || !strings.Contains(err.Error(), "does not match public key") {
		t.Fatalf("sign with mismatched key: got %v, want mismatch error", err)
	}

	var reformatted bytes.Buffer
	if err := json.Indent(&reformatted, oldBody, "", "    "); err != nil {
		t.Fatal(err)
	}
	writeFixture(t, oldRelease, reformatted.Bytes())
	if err := checkImmutable(root, prev); err != nil {
		t.Fatalf("reformatted release fields are unchanged: %v", err)
	}
	changed := bytes.Replace(oldBody, fmt.Appendf(nil, "%064x", 1), []byte(digest), 1)
	writeFixture(t, oldRelease, changed)
	if err := checkImmutable(root, prev); err == nil || !strings.Contains(err.Error(), "quill/1.0.0: artifacts[0].sha256") {
		t.Fatalf("check changed release: got %v, want changed sha256 field", err)
	}
	if err := os.RemoveAll(oldDir); err != nil {
		t.Fatal(err)
	}
	if err := checkImmutable(root, prev); err != nil {
		t.Fatalf("delisting a published release: %v", err)
	}
}
