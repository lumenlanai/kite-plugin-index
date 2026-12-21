package main

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// fetchCore registers the bundled ops package from a core repository release: it downloads
// ops-release.json and the package, checks both digests against the unsigned release file,
// and writes releases/ops/<version>/ as a bundled release that remembers where it came from.
// Signing happens later, when the directory is published.
func (f packageFetcher) fetchCore(root, tag string) error {
	if !coreTagPattern.MatchString(tag) {
		return fmt.Errorf("invalid core release tag %q", tag)
	}
	source := releaseSource{Origin: originCoreRelease, CoreTag: tag}
	raw, err := f.download(source.packageAddress(f.baseURL, "ops-release.json"), "")
	if err != nil {
		return fmt.Errorf("ops-release.json: %w", err)
	}
	var fields map[string]json.RawMessage
	var release struct {
		releaseID
		Protocol       string     `json:"protocol"`
		ManifestSHA256 string     `json:"manifestSha256"`
		Artifacts      []artifact `json:"artifacts"`
	}
	if err := json.Unmarshal(raw, &fields); err != nil || json.Unmarshal(raw, &release) != nil {
		return fmt.Errorf("ops-release.json: invalid JSON")
	}
	if release.Name != coreReleasePlugin || !validVersion(release.Version) || len(release.Artifacts) == 0 {
		return fmt.Errorf("ops-release.json must describe the %s package with at least one artifact", coreReleasePlugin)
	}
	var manifestBody []byte
	for _, artifact := range release.Artifacts {
		if !validArtifactURL(artifact.URL, release.Name, release.Version) {
			return fmt.Errorf("invalid artifact for platform %q", artifact.Platform)
		}
		body, err := f.fetchPackage(source, artifact)
		if err != nil {
			return fmt.Errorf("%s: %w", artifact.Platform, err)
		}
		inside, err := zipFile(body, "plugin.json")
		if err != nil {
			return fmt.Errorf("%s: %w", artifact.Platform, err)
		}
		if digest := sha256.Sum256(inside); !strings.EqualFold(hex.EncodeToString(digest[:]), release.ManifestSHA256) {
			return fmt.Errorf("%s: plugin.json in the package does not match manifestSha256", artifact.Platform)
		}
		manifestBody = inside
	}
	// The core writes an unsigned official release file; the directory lists the package as bundled.
	fields["source"] = json.RawMessage(`"builtin"`)
	fields["origin"] = json.RawMessage(`"` + originCoreRelease + `"`)
	fields["coreTag"], _ = json.Marshal(tag)
	data, err := json.MarshalIndent(fields, "", "  ")
	if err != nil {
		return err
	}
	dir := filepath.Join(root, "releases", release.Name, release.Version)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}
	for name, content := range map[string][]byte{"plugin.json": manifestBody, "release.json": append(data, '\n')} {
		path := filepath.Join(dir, name)
		if previous, err := os.ReadFile(path); err == nil && !bytes.Equal(previous, content) {
			return fmt.Errorf("%s already exists with different content: published releases are immutable", path)
		}
		if err := os.WriteFile(path, content, 0644); err != nil {
			return err
		}
	}
	if _, err := readRelease(dir, release.Name, release.Version); err != nil {
		return fmt.Errorf("%s: %w", dir, err)
	}
	return nil
}

func zipFile(body []byte, name string) ([]byte, error) {
	pkg, err := zip.NewReader(bytes.NewReader(body), int64(len(body)))
	if err != nil {
		return nil, err
	}
	for _, file := range pkg.File {
		if file.Name != name {
			continue
		}
		if !file.Mode().IsRegular() || file.UncompressedSize64 > maxPackageJSONBytes {
			return nil, fmt.Errorf("invalid %s in the package", name)
		}
		stream, err := file.Open()
		if err != nil {
			return nil, err
		}
		defer stream.Close()
		return io.ReadAll(io.LimitReader(stream, maxPackageJSONBytes))
	}
	return nil, fmt.Errorf("%s is missing from the package", name)
}
