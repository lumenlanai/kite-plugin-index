package main

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCheckPackagesRequiresGuide(t *testing.T) {
	const tools = `,"tools":{"list_notes":{"server":"quill","risk":"read"}}`
	const app = `,"app":{"views":[]}`
	const guide = "skills/quill/SKILL.md"
	const missing = "needs one skills/<name>/SKILL.md"
	for _, tc := range []struct {
		name      string
		declares  string // what follows toolPrefix in the manifest
		protocol  string
		guides    []map[string][]byte // one per platform
		published bool
		wantError string
	}{
		{name: "tools with a guide", protocol: "1.3", declares: tools, guides: []map[string][]byte{{guide: []byte("guide")}}},
		{name: "tools without a guide", protocol: "1.3", declares: tools, guides: []map[string][]byte{nil}, wantError: missing},
		{name: "app without a guide", protocol: "1.3", declares: app, guides: []map[string][]byte{nil}, wantError: missing},
		{name: "a later protocol", protocol: "1.4", declares: tools, guides: []map[string][]byte{nil}, wantError: missing},
		{name: "one platform without it", protocol: "1.3", declares: tools,
			guides: []map[string][]byte{{guide: []byte("guide")}, nil}, wantError: "(platform-1): protocol"},
		{name: "outside a named directory", protocol: "1.3", declares: tools,
			guides: []map[string][]byte{{"skills/SKILL.md": []byte("guide")}}, wantError: missing},
		{name: "two guides", protocol: "1.3", declares: tools,
			guides: []map[string][]byte{{guide: []byte("guide"), "skills/other/SKILL.md": []byte("guide")}}, wantError: "has 2"},
		{name: "empty guide", protocol: "1.3", declares: tools, guides: []map[string][]byte{{guide: nil}}, wantError: "is empty"},
		{name: "protocol 1.2", protocol: "1.2", declares: tools, guides: []map[string][]byte{nil}},
		{name: "neither tools nor an app", protocol: "1.3", guides: []map[string][]byte{nil}},
		{name: "already published", protocol: "1.3", declares: tools, guides: []map[string][]byte{nil}, published: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root, _ := fixture(t)
			manifest := fmt.Appendf(nil, `{"name":"quill","version":"1.0.0","extensions":{"com.lumenlan.kite":{"protocol":%q,"toolPrefix":"quill"%s}}}`,
				tc.protocol, tc.declares)
			packages := make(map[string][]byte)
			var artifacts []artifact
			for i, files := range tc.guides {
				entries := map[string][]byte{"plugin.json": manifest, "mcp.json": []byte("{}")}
				for name, data := range files {
					entries[name] = data
				}
				body := fixtureZIP(t, entries)
				file := fmt.Sprintf("quill-%d.zip", i)
				artifacts = append(artifacts, artifact{
					Platform: fmt.Sprintf("platform-%d", i),
					URL:      "https://plugins.lumenlan.com/v1/packages/quill/1.0.0/" + file,
					SHA256:   fmt.Sprintf("%x", sha256.Sum256(body)),
				})
				packages["/lumenlanai/kite-plugin-quill/releases/download/v1.0.0/"+file] = body
			}
			writeRelease(t, root, "quill", "1.0.0", "official", "", manifest, artifacts)
			previous := ""
			if tc.published {
				previous = filepath.Join(root, "previous.json")
				old, err := os.ReadFile(filepath.Join(root, "releases", "quill", "1.0.0", "release.json"))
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
			err = newPackageFetcher(server.URL).checkPackages(releases, true)
			if tc.wantError == "" && err != nil ||
				tc.wantError != "" && (err == nil || !strings.Contains(err.Error(), tc.wantError)) {
				t.Fatalf("check-packages error = %v, want %q", err, tc.wantError)
			}
		})
	}
}
