package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"unicode/utf8"

	"github.com/lumenlanai/kite/pluginsdk/manifest"
)

const maxDetailBytes = 4 << 20

// summarize writes one summary for every release listed in the directory at indexPath, and the
// detail and icon files they name under out. Everything comes from the verified packages, and
// nothing is written unless every release succeeds.
func (f packageFetcher) summarize(root, indexPath, out string) error {
	index, err := readJSON[directory](indexPath)
	if err != nil {
		return err
	}
	listed, err := readPublished(indexPath)
	if err != nil {
		return err
	}
	releases, _, err := loadSources(root)
	if err != nil {
		return err
	}
	// Sources are ordered by name, then by registered version.
	releases = slices.DeleteFunc(releases, func(r releaseSource) bool { return listed[r.releaseID] == nil })
	if len(releases) != len(listed) {
		return fmt.Errorf("directory lists %d releases, releases/ has %d of them", len(listed), len(releases))
	}
	files := make(map[string][]byte)
	index.Summaries = make([]manifest.Summary, 0, len(listed))
	for _, release := range releases {
		summary, err := f.summarizeRelease(release, files)
		if err != nil {
			return fmt.Errorf("%s: %w", release.releaseID, err)
		}
		index.Summaries = append(index.Summaries, summary)
	}
	for _, dir := range []string{"details", "icons"} {
		if err := os.MkdirAll(filepath.Join(out, "v1", dir), 0755); err != nil {
			return err
		}
	}
	for _, name := range slices.Sorted(maps.Keys(files)) {
		if err := os.WriteFile(filepath.Join(out, "v1", name), files[name], 0644); err != nil {
			return err
		}
	}
	return writeJSON(indexPath, index)
}

// summarizeRelease reads the release's package and adds its detail and icon to files, keyed by
// their path under v1/.
func (f packageFetcher) summarizeRelease(release releaseSource, files map[string][]byte) (manifest.Summary, error) {
	var none manifest.Summary
	chosen := release.Artifacts[max(0, slices.IndexFunc(release.Artifacts, func(a artifact) bool { return a.Platform == "any" }))]
	body, err := f.fetchPackage(release, chosen)
	if err != nil {
		return none, err
	}
	index, err := newZipIndex(body)
	if err != nil {
		return none, err
	}
	plugin, err := index.read("plugin.json", maxPackageJSONBytes)
	if err != nil {
		return none, err
	}
	if !bytes.Equal(plugin, release.Manifest) {
		return none, fmt.Errorf("plugin.json in the package does not match manifestSha256")
	}
	mcp, err := index.read("mcp.json", maxPackageJSONBytes)
	if err != nil {
		return none, err
	}
	skill, err := readSkill(index)
	if err != nil {
		return none, err
	}
	if !utf8.Valid(plugin) || !utf8.Valid(mcp) || !utf8.Valid(skill) {
		return none, fmt.Errorf("package text is not UTF-8")
	}
	parsed, err := manifest.Parse(plugin, mcp)
	if err != nil {
		return none, fmt.Errorf("invalid plugin package: %w", err)
	}

	// As the core does, an icon entry that cannot be used is left out rather than refused.
	candidates := make(map[string][]byte)
	for _, name := range []string{"assets/icon.svg", "assets/icon.png"} {
		if data, err := index.read(name, manifest.MaxIconBytes); err == nil {
			candidates[name] = data
		}
	}
	if icon, ok := manifest.SelectIcon(candidates); ok {
		parsed.Icon = &icon.IconRef
		files[path.Join("icons", icon.SHA256)] = icon.Body
	}

	detail, err := json.Marshal(manifest.Detail{Plugin: string(plugin), MCP: string(mcp), Skill: string(skill)})
	if err != nil {
		return none, err
	}
	if len(detail) > maxDetailBytes {
		return none, fmt.Errorf("detail exceeds 4 MiB")
	}
	summary := parsed.Summary(release.Source)
	summary.DetailSHA256 = fmt.Sprintf("%x", sha256.Sum256(detail))
	files[path.Join("details", summary.DetailSHA256+".json")] = detail
	return summary, nil
}

// readSkill returns the package's one skills/<name>/SKILL.md, or nothing when it has none.
func readSkill(index zipIndex) ([]byte, error) {
	switch names := guideNames(index); len(names) {
	case 0:
		return nil, nil
	case 1:
		return index.read(names[0], maxGuideBytes)
	default:
		return nil, fmt.Errorf("package has %d SKILL.md files", len(names))
	}
}
