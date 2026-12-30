package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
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

// trustedBundled reports whether a release may claim the bundled-app standing: a package taken
// from a core release, which readRelease allows only for the apps in core-apps.json. The claim comes from where the package is fetched, never from release.json fields alone.
func (r releaseSource) trustedBundled() bool {
	return r.Source == "builtin" && r.Origin == originCoreRelease
}

// checkApps runs the package checks that apply to apps.
func (f packageFetcher) checkApps(releases []releaseSource) error {
	return f.checkPackages(releases, false)
}

// checkPackages downloads every platform package of the releases once. Each package must carry the
// registered plugin.json byte for byte and the guide its protocol requires. From protocol 1.5 every
// package is parsed by the contract suite, including non-app plugins with notify; for a release that
// declares an app, all platforms must carry byte-identical view files that pass the app checks. With
// icons set it also runs the icon checks on the same download.
func (f packageFetcher) checkPackages(releases []releaseSource, icons bool) error {
	for _, release := range releases {
		var referenceIcons, referenceViews map[string][]byte
		for _, artifact := range release.Artifacts {
			fail := func(err error) error { return fmt.Errorf("%s (%s): %w", release.releaseID, artifact.Platform, err) }
			body, err := f.fetchPackage(release, artifact)
			if err != nil {
				return fail(err)
			}
			index, err := newZipIndex(body)
			if err != nil {
				return fail(err)
			}
			registered, err := index.read("plugin.json", maxPackageJSONBytes)
			if err != nil {
				return fail(err)
			}
			if !bytes.Equal(registered, release.Manifest) {
				return fail(fmt.Errorf("plugin.json in the package differs from the registered manifest"))
			}
			if needsGuide(release.Manifest) {
				if err := checkGuide(index); err != nil {
					return fail(err)
				}
			}
			if icons {
				found, err := packageIcons(body)
				if err != nil {
					return fail(err)
				}
				if referenceIcons == nil {
					referenceIcons = found
				} else if !maps.EqualFunc(referenceIcons, found, bytes.Equal) {
					return fail(fmt.Errorf("icons differ across platforms"))
				}
			}
			if !hasApp(release.Manifest) {
				manifestProtocol, protocolErr := readManifestProtocol(release.Manifest)
				if protocolErr == nil && legacyProtocol(release.Protocol) && legacyProtocol(manifestProtocol) {
					continue
				}
				mcpJSON, err := index.read("mcp.json", maxPackageJSONBytes)
				if err != nil {
					return fail(err)
				}
				if _, err := manifest.Parse(release.Manifest, mcpJSON); err != nil {
					return fail(fmt.Errorf("invalid plugin package: %w", err))
				}
				continue
			}
			views, err := checkAppPackage(index, release)
			if err != nil {
				return fail(err)
			}
			if referenceViews == nil {
				referenceViews = views
				continue
			}
			for name, data := range referenceViews {
				if !bytes.Equal(data, views[name]) {
					return fail(fmt.Errorf("view %s differs across platforms", name))
				}
			}
		}
	}
	return nil
}

// checkAppPackage runs the contract suite's app checks on one package and returns its views by name.
func checkAppPackage(index zipIndex, release releaseSource) (map[string][]byte, error) {
	bundled := release.trustedBundled()
	if release.Source == "builtin" && !bundled {
		return nil, fmt.Errorf("a bundled app must be a listed package taken from a core release")
	}
	mcpJSON, err := index.read("mcp.json", maxPackageJSONBytes)
	if err != nil {
		return nil, err
	}
	m, err := manifest.Parse(release.Manifest, mcpJSON)
	if err != nil {
		return nil, fmt.Errorf("invalid plugin package: %w", err)
	}
	if m.App == nil {
		return nil, fmt.Errorf("package manifest has no app section")
	}
	views := make(map[string][]byte, len(m.App.Views))
	for _, view := range m.App.Views {
		data, err := index.read(path.Clean(view.File), manifest.MaxViewBytes)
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
	// An app with dependencies uses their tools, one with permissions gets
	// the tools they open, and one with file handlers opens files, so each may
	// have none of its own.
	if len(expanded) == 0 && !delegated && len(m.Dependencies) == 0 && len(m.App.Permissions) == 0 && len(m.App.FileHandlers) == 0 {
		return nil, fmt.Errorf("app uses expands to no tools")
	}
	used := make(map[string]bool, len(expanded))
	for name := range expanded {
		used[name] = true
	}
	for _, handler := range m.App.FileHandlers {
		if handler.ExtractTool != "" {
			used[handler.ExtractTool] = true
		}
	}
	for name := range used {
		tool := m.Tools[name]
		if tool.Risk == "" || tool.Risk == "unrated" || strings.TrimSpace(tool.Label.ZH) == "" || strings.TrimSpace(tool.Label.EN) == "" {
			return nil, fmt.Errorf("app tool %s needs a risk and zh/en labels", name)
		}
	}
	return views, nil
}
