package main

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCheckIcons(t *testing.T) {
	var imageBytes bytes.Buffer
	if err := png.Encode(&imageBytes, image.NewRGBA(image.Rect(0, 0, 16, 16))); err != nil {
		t.Fatal(err)
	}
	// Both PNGs decode. The trailing byte distinguishes their original bytes.
	pngA := append(bytes.Clone(imageBytes.Bytes()), 0)
	pngB := append(bytes.Clone(imageBytes.Bytes()), 1)
	svg := []byte(`<svg xmlns="http://www.w3.org/2000/svg"><rect width="16" height="16"/></svg>`)
	good := fixtureZIP(t, map[string][]byte{"assets/icon.png": pngA, "assets/icon.svg": svg})
	changed := fixtureZIP(t, map[string][]byte{"assets/icon.png": pngB, "assets/icon.svg": svg})
	empty := fixtureZIP(t, nil)
	for _, tc := range []struct {
		name      string
		packages  [][]byte
		badDigest bool
		published bool
		wantError string
	}{
		{name: "both formats", packages: [][]byte{good, good}},
		{name: "valid PNG with different bytes", packages: [][]byte{changed, changed}},
		{name: "SVG only", packages: [][]byte{fixtureZIP(t, map[string][]byte{"assets/icon.svg": svg})},
			wantError: "assets/icon.png is required"},
		{name: "icons differ by one byte", packages: [][]byte{good, changed}, wantError: "icons differ across platforms"},
		{name: "extra asset", packages: [][]byte{fixtureZIP(t, map[string][]byte{
			"assets/icon.png": pngA, "assets/extra.txt": []byte("extra"),
		})}, wantError: "unexpected asset"},
		{name: "script with valid PNG", packages: [][]byte{fixtureZIP(t, map[string][]byte{
			"assets/icon.png": pngA,
			"assets/icon.svg": []byte(`<svg xmlns="http://www.w3.org/2000/svg"><script/></svg>`),
		})}, wantError: "invalid assets/icon.svg"},
		{name: "invalid PNG with valid SVG", packages: [][]byte{fixtureZIP(t, map[string][]byte{
			"assets/icon.png": []byte("invalid"), "assets/icon.svg": svg,
		})}, wantError: "invalid assets/icon.png"},
		{name: "digest mismatch", packages: [][]byte{good}, badDigest: true, wantError: "sha256 does not match"},
		{name: "no icons", packages: [][]byte{empty, empty}},
		{name: "already published", packages: [][]byte{good}, badDigest: true, published: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root, _ := fixture(t)
			packages := make(map[string][]byte)
			var artifacts []artifact
			for i, body := range tc.packages {
				name := fmt.Sprintf("quill %d.zip", i)
				artifacts = append(artifacts, artifact{
					Platform: fmt.Sprintf("platform-%d", i),
					URL:      fmt.Sprintf("https://plugins.lumenlan.com/v1/packages/quill/1.0.0/quill%%20%d.zip", i),
					SHA256:   fmt.Sprintf("%x", sha256.Sum256(body)),
				})
				packages["/lumenlanai/kite-plugin-quill/releases/download/v1.0.0/"+name] = body
			}
			if tc.badDigest {
				artifacts[0].SHA256 = strings.Repeat("0", 64)
			}
			dir := addRelease(t, root, "1.0.0", artifacts...)
			previous := ""
			if tc.published {
				previous = filepath.Join(root, "previous.json")
				old, err := os.ReadFile(filepath.Join(dir, "release.json"))
				if err != nil {
					t.Fatal(err)
				}
				if err := writeJSON(previous, directory{Plugins: []json.RawMessage{old}}); err != nil {
					t.Fatal(err)
				}
			}
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				body, ok := packages[req.URL.Path]
				if !ok || tc.published {
					t.Errorf("unexpected package request: %s", req.URL.Path)
					http.NotFound(w, req)
					return
				}
				w.Write(body)
			}))
			defer server.Close()

			releases, err := addedReleases(root, previous)
			if err != nil {
				t.Fatal(err)
			}
			err = newPackageFetcher(server.URL).checkIcons(releases)
			if tc.wantError == "" && err != nil ||
				tc.wantError != "" && (err == nil || !strings.Contains(err.Error(), tc.wantError)) {
				t.Fatalf("check-icons error = %v, want %q", err, tc.wantError)
			}
		})
	}
}

func fixtureZIP(t *testing.T, entries map[string][]byte) []byte {
	t.Helper()
	var body bytes.Buffer
	archive := zip.NewWriter(&body)
	for name, data := range entries {
		out, err := archive.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := out.Write(data); err != nil {
			t.Fatal(err)
		}
	}
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
	return body.Bytes()
}
