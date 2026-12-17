package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

func (r releaseID) outputDir(out string) string {
	return filepath.Join(out, "v1", "packages", r.Name, r.Version)
}

func (f packageFetcher) stage(root, prev, out string) error {
	releases, err := addedReleases(root, prev)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(out, 0755); err != nil {
		return err
	}
	temp, err := os.MkdirTemp(out, ".stage-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(temp)
	if err := os.MkdirAll(filepath.Join(temp, "v1", "packages"), 0755); err != nil {
		return err
	}
	for _, release := range releases {
		if err := f.stageRelease(temp, release); err != nil {
			return fmt.Errorf("%s: %w", release.releaseID, err)
		}
	}
	return os.Rename(filepath.Join(temp, "v1"), filepath.Join(out, "v1"))
}

func (f packageFetcher) stageRelease(out string, release releaseSource) error {
	dir := release.outputDir(out)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}
	filenames := make(map[string]string)
	for _, artifact := range release.Artifacts {
		filename, err := artifact.filename()
		if err != nil {
			return err
		}
		if filename == "release.json" || filename == "plugin.json" || strings.HasSuffix(filename, ".sig") {
			return fmt.Errorf("artifact filename %q is reserved", filename)
		}
		if previous, ok := filenames[filename]; ok && !strings.EqualFold(previous, artifact.SHA256) {
			return fmt.Errorf("artifacts disagree on sha256 for %q", filename)
		}
		body, err := f.fetchPackage(release.Name, release.Version, artifact)
		if err != nil {
			return fmt.Errorf("%s: %w", artifact.Platform, err)
		}
		if err := os.WriteFile(filepath.Join(dir, filename), body, 0644); err != nil {
			return err
		}
		filenames[filename] = artifact.SHA256
	}
	if err := os.WriteFile(filepath.Join(dir, "release.json"), release.JSON, 0644); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "plugin.json"), release.Manifest, 0644)
}
