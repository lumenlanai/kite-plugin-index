package main

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"path"
	"regexp"
	"strings"

	"github.com/lumenlanai/kite/pluginsdk/manifest"
)

const maxPackageJSONBytes = 1 << 20

// rootKiteUI matches an <html> start tag that carries data-kite-ui.
var rootKiteUI = regexp.MustCompile(`(?is)<html(?:\s[^>]*)?\sdata-kite-ui\s*=`)

// hasApp reports whether a registered manifest declares an app section.
func hasApp(manifestJSON []byte) bool {
	var plugin struct {
		Extensions struct {
			Kite struct {
				App json.RawMessage `json:"app"`
			} `json:"com.lumenlan.kite"`
		} `json:"extensions"`
	}
	return json.Unmarshal(manifestJSON, &plugin) == nil && len(plugin.Extensions.Kite.App) != 0 &&
		string(plugin.Extensions.Kite.App) != "null"
}

// checkApps downloads each platform package of every release that declares an app and checks
// the app section: all platforms carry byte-identical view files that pass the contract suite's
// app checks, and bundled apps build their views with the Kite app UI library.
func (f packageFetcher) checkApps(releases []releaseSource) error {
	for _, release := range releases {
		if !hasApp(release.Manifest) {
			continue
		}
		var reference map[string][]byte
		for _, artifact := range release.Artifacts {
			body, err := f.fetchPackage(release, artifact)
			if err != nil {
				return fmt.Errorf("%s (%s): %w", release.releaseID, artifact.Platform, err)
			}
			views, err := checkAppPackage(body, release)
			if err != nil {
				return fmt.Errorf("%s (%s): %w", release.releaseID, artifact.Platform, err)
			}
			if reference == nil {
				reference = views
				continue
			}
			for name, data := range reference {
				if !bytes.Equal(data, views[name]) {
					return fmt.Errorf("%s (%s): view %s differs across platforms", release.releaseID, artifact.Platform, name)
				}
			}
		}
	}
	return nil
}

// checkAppPackage runs the contract suite's app checks on one package and returns its views by name.
func checkAppPackage(body []byte, release releaseSource) (map[string][]byte, error) {
	pkg, err := zip.NewReader(bytes.NewReader(body), int64(len(body)))
	if err != nil {
		return nil, err
	}
	files := make(map[string]*zip.File, len(pkg.File))
	for _, file := range pkg.File {
		files[file.Name] = file
	}
	read := func(name string, limit int64) ([]byte, error) {
		file := files[name]
		if file == nil || !file.Mode().IsRegular() || int64(file.UncompressedSize64) > limit {
			return nil, fmt.Errorf("package file %s is missing or too large", name)
		}
		stream, err := file.Open()
		if err != nil {
			return nil, err
		}
		defer stream.Close()
		data, err := io.ReadAll(io.LimitReader(stream, limit+1))
		if err != nil {
			return nil, err
		}
		if int64(len(data)) > limit {
			return nil, fmt.Errorf("package file %s is too large", name)
		}
		return data, nil
	}
	pluginJSON, err := read("plugin.json", maxPackageJSONBytes)
	if err != nil {
		return nil, err
	}
	if !bytes.Equal(pluginJSON, release.Manifest) {
		return nil, fmt.Errorf("plugin.json in the package differs from the registered manifest")
	}
	mcpJSON, err := read("mcp.json", maxPackageJSONBytes)
	if err != nil {
		return nil, err
	}
	m, err := manifest.Parse(pluginJSON, mcpJSON)
	if err != nil {
		return nil, fmt.Errorf("invalid plugin package: %w", err)
	}
	if m.App == nil {
		return nil, fmt.Errorf("package manifest has no app section")
	}
	bundled := release.Source == "builtin"
	views := make(map[string][]byte, len(m.App.Views))
	for _, view := range m.App.Views {
		data, err := read(path.Clean(view.File), manifest.MaxViewBytes)
		if err != nil {
			return nil, fmt.Errorf("app view %s: %w", view.Name, err)
		}
		if err := manifest.CheckView(data); err != nil {
			return nil, fmt.Errorf("app view %s: %w", view.Name, err)
		}
		if bundled && !rootKiteUI.Match(data) {
			return nil, fmt.Errorf("app view %s: the root element of a bundled app must carry data-kite-ui", view.Name)
		}
		views[view.Name] = data
	}
	expanded := make(map[string]bool)
	delegated := false
	for _, selector := range m.App.Uses {
		switch {
		case selector == "self:*":
			for name, tool := range m.Tools {
				if !tool.Internal {
					expanded[name] = true
				}
			}
		case strings.HasPrefix(selector, "kite:") || strings.HasPrefix(selector, "category:"):
			if !bundled {
				return nil, fmt.Errorf("app uses %q is only for bundled apps", selector)
			}
			delegated = true
		default:
			if tool, ok := m.Tools[selector]; !ok || tool.Internal {
				return nil, fmt.Errorf("app uses invalid tool %q", selector)
			}
			expanded[selector] = true
		}
	}
	if len(expanded) == 0 && !delegated {
		return nil, fmt.Errorf("app uses expands to no tools")
	}
	for name := range expanded {
		tool := m.Tools[name]
		if tool.Risk == "" || tool.Risk == "unrated" || strings.TrimSpace(tool.Label.ZH) == "" || strings.TrimSpace(tool.Label.EN) == "" {
			return nil, fmt.Errorf("app tool %s needs a risk and zh/en labels", name)
		}
	}
	return views, nil
}
