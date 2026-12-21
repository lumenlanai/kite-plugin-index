package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// coreReleaseInfo is the part of GitHub's release metadata that matters here.
type coreReleaseInfo struct {
	TagName    string      `json:"tag_name"`
	Draft      bool        `json:"draft"`
	Prerelease bool        `json:"prerelease"`
	Assets     []coreAsset `json:"assets"`
}

type coreAsset struct {
	Name string `json:"name"`
}

func (r coreReleaseInfo) lists(name string) bool {
	return slices.ContainsFunc(r.Assets, func(asset coreAsset) bool { return asset.Name == name })
}

// fetchCore registers the bundled ops package from a core repository release. The repository is
// fixed. The release is read by tag through the API and must not be a draft; a pre-release is accepted
// because the ops package is signed into the directory before the core release turns official. Only
// the assets that release lists are fetched: ops-release.json and the packages it names. Both digests
// are checked against the unsigned release file, then releases/ops/<version>/ is written as a bundled
// release that remembers where it came from. Signing happens later, when the directory is published.
func (f packageFetcher) fetchCore(root, tag string) error {
	if !coreTagPattern.MatchString(tag) {
		return fmt.Errorf("invalid core release tag %q", tag)
	}
	var info coreReleaseInfo
	if err := f.getJSON(f.apiURL+"/repos/"+coreRepository+"/releases/tags/"+tag, &info); err != nil {
		return fmt.Errorf("core release %s: %w", tag, err)
	}
	if info.TagName != tag || info.Draft {
		return fmt.Errorf("core release %s is not a published release of that tag", tag)
	}
	if !info.lists("ops-release.json") {
		return fmt.Errorf("core release %s does not list ops-release.json", tag)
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
		filename, err := artifact.filename()
		if err != nil || !info.lists(filename) {
			return fmt.Errorf("%s: core release %s does not list %q", artifact.Platform, tag, filename)
		}
		body, err := f.fetchPackage(source, artifact)
		if err != nil {
			return fmt.Errorf("%s: %w", artifact.Platform, err)
		}
		index, err := newZipIndex(body)
		if err != nil {
			return fmt.Errorf("%s: %w", artifact.Platform, err)
		}
		inside, err := index.read("plugin.json", maxPackageJSONBytes)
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
