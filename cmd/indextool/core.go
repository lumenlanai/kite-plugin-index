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

// fetchCore registers the bundled app packages listed in core-apps.json, each from the core
// repository release named there. The repository is fixed. A release is read by tag through the API
// and must not be a draft; a pre-release is accepted because the apps are signed into the directory
// before the core release turns official. Only the assets that release lists are fetched:
// <name>-release.json and the packages it names. Both digests are checked against the unsigned
// release file, then releases/<name>/<version>/ is written as a bundled release that remembers where
// it came from. Nothing is written until every app has passed. Signing happens later, when the
// directory is published.
func (f packageFetcher) fetchCore(root string) error {
	apps, err := coreApps(root)
	if err != nil {
		return err
	}
	names := coreAppNames(apps)
	releases := make(map[string]coreReleaseInfo)
	entries := make([]coreEntry, 0, len(apps))
	for _, app := range apps {
		info, ok := releases[app.CoreTag]
		if !ok {
			if err := f.getJSON(f.apiURL+"/repos/"+coreRepository+"/releases/tags/"+app.CoreTag, &info); err != nil {
				return fmt.Errorf("core release %s: %w", app.CoreTag, err)
			}
			if info.TagName != app.CoreTag || info.Draft {
				return fmt.Errorf("core release %s is not a published release of that tag", app.CoreTag)
			}
			releases[app.CoreTag] = info
		}
		entry, err := f.fetchCoreApp(root, info, app.Name, names)
		if err != nil {
			return err
		}
		entries = append(entries, entry)
	}
	// Two apps may resolve to the same name and version under different core tags. Refuse
	// before writing anything if those entries would disagree, just like an existing entry.
	planned := make(map[string][]byte)
	for _, entry := range entries {
		for name, content := range entry.files {
			path := filepath.Join(entry.dir, name)
			if previous, ok := planned[path]; ok && !bytes.Equal(previous, content) {
				return fmt.Errorf("%s already exists with different content: published releases are immutable", path)
			}
			planned[path] = content
		}
	}
	for _, entry := range entries {
		if err := os.MkdirAll(entry.dir, 0755); err != nil {
			return err
		}
		for name, content := range entry.files {
			if err := os.WriteFile(filepath.Join(entry.dir, name), content, 0644); err != nil {
				return err
			}
		}
	}
	return nil
}

// coreEntry is a checked releases/<name>/<version> directory that has not been written yet.
type coreEntry struct {
	dir   string
	files map[string][]byte
}

func (f packageFetcher) fetchCoreApp(root string, info coreReleaseInfo, name string, apps []string) (coreEntry, error) {
	tag, releaseFile := info.TagName, name+"-release.json"
	if !info.lists(releaseFile) {
		return coreEntry{}, fmt.Errorf("core release %s does not list %s", tag, releaseFile)
	}
	source := releaseSource{Origin: originCoreRelease, CoreTag: tag}
	raw, err := f.download(source.packageAddress(f.baseURL, releaseFile), "")
	if err != nil {
		return coreEntry{}, fmt.Errorf("%s: %w", releaseFile, err)
	}
	if err := checkUniqueJSONKeys(raw); err != nil {
		return coreEntry{}, fmt.Errorf("%s: %w", releaseFile, err)
	}
	var fields map[string]json.RawMessage
	var release struct {
		releaseID
		Protocol       string     `json:"protocol"`
		ManifestSHA256 string     `json:"manifestSha256"`
		Artifacts      []artifact `json:"artifacts"`
	}
	if err := json.Unmarshal(raw, &fields); err != nil || json.Unmarshal(raw, &release) != nil {
		return coreEntry{}, fmt.Errorf("%s: invalid JSON", releaseFile)
	}
	if release.Name != name || !validVersion(release.Version) || len(release.Artifacts) == 0 {
		return coreEntry{}, fmt.Errorf("%s must describe the %s package with at least one artifact", releaseFile, name)
	}
	var manifestBody []byte
	for _, artifact := range release.Artifacts {
		if !validArtifactURL(artifact.URL, release.Name, release.Version) {
			return coreEntry{}, fmt.Errorf("invalid artifact for platform %q", artifact.Platform)
		}
		filename, err := artifact.filename()
		if err != nil || !info.lists(filename) {
			return coreEntry{}, fmt.Errorf("%s: core release %s does not list %q", artifact.Platform, tag, filename)
		}
		body, err := f.fetchPackage(source, artifact)
		if err != nil {
			return coreEntry{}, fmt.Errorf("%s: %w", artifact.Platform, err)
		}
		index, err := newZipIndex(body)
		if err != nil {
			return coreEntry{}, fmt.Errorf("%s: %w", artifact.Platform, err)
		}
		inside, err := index.read("plugin.json", maxPackageJSONBytes)
		if err != nil {
			return coreEntry{}, fmt.Errorf("%s: %w", artifact.Platform, err)
		}
		if digest := sha256.Sum256(inside); !strings.EqualFold(hex.EncodeToString(digest[:]), release.ManifestSHA256) {
			return coreEntry{}, fmt.Errorf("%s: plugin.json in the package does not match manifestSha256", artifact.Platform)
		}
		manifestBody = inside
	}
	// The core writes an unsigned official release file; the directory lists the package as bundled.
	fields["source"] = json.RawMessage(`"builtin"`)
	fields["origin"] = json.RawMessage(`"` + originCoreRelease + `"`)
	fields["coreTag"], _ = json.Marshal(tag)
	data, err := json.MarshalIndent(fields, "", "  ")
	if err != nil {
		return coreEntry{}, err
	}
	entry := coreEntry{
		dir:   filepath.Join(root, "releases", release.Name, release.Version),
		files: map[string][]byte{"plugin.json": manifestBody, "release.json": append(data, '\n')},
	}
	for name, content := range entry.files {
		path := filepath.Join(entry.dir, name)
		if previous, err := os.ReadFile(path); err == nil && !bytes.Equal(previous, content) {
			return coreEntry{}, fmt.Errorf("%s already exists with different content: published releases are immutable", path)
		}
	}
	if _, err := checkRelease(entry.files["release.json"], manifestBody, release.Name, release.Version, apps); err != nil {
		return coreEntry{}, fmt.Errorf("%s: %w", entry.dir, err)
	}
	return entry, nil
}
