package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

var (
	namePattern     = regexp.MustCompile(`^[a-z][a-z0-9-]{1,39}$`)
	prefixPattern   = regexp.MustCompile(`^[a-z][a-z0-9]{1,15}$`)
	versionPattern  = regexp.MustCompile(`^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(-([0-9A-Za-z-]+(\.[0-9A-Za-z-]+)*))?(\+[0-9A-Za-z-]+(\.[0-9A-Za-z-]+)*)?$`)
	protocolPattern = regexp.MustCompile(`^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$`)
)

type reservedName struct {
	Name       string `json:"name"`
	ToolPrefix string `json:"toolPrefix"`
}

func (p reservedName) valid() bool {
	return namePattern.MatchString(p.Name) && prefixPattern.MatchString(p.ToolPrefix)
}

type releaseSource struct {
	releaseID
	JSON      json.RawMessage
	Manifest  json.RawMessage
	Identity  reservedName
	Artifacts []artifact
	Protocol  string
	// Source is the release.json source ("official" or "builtin").
	Source string
	// Origin is empty for a package from the plugin's own repository, or originCoreRelease for a
	// bundled package taken from a release of the core repository (published as CoreTag).
	Origin  string
	CoreTag string
}

const (
	originCoreRelease = "core-release"
	coreRepository    = "lumenlanai/kite"
)

var coreTagPattern = regexp.MustCompile(`^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(?:-rc[1-9][0-9]*)?$`)

type releaseID struct {
	Name    string `json:"name"`
	Version string `json:"version"`
}

func (r releaseID) String() string {
	return r.Name + "/" + r.Version
}

type artifact struct {
	Platform string `json:"platform"`
	URL      string `json:"url"`
	SHA256   string `json:"sha256"`
}

type builtinEntry struct {
	Name     string   `json:"name"`
	Editions []string `json:"editions"`
}

type builtinSource struct {
	Entry    builtinEntry
	Identity reservedName
}

// coreApp is a bundled app and the core release its package is taken from.
type coreApp struct {
	Name    string `json:"name"`
	CoreTag string `json:"coreTag"`
}

// coreApps reads core-apps.json, the bundled apps that core releases carry. Each entry names an
// app and the core release its package is taken from, so that a new release of one leaves the
// published packages of the others alone. The same app may be listed for several core releases so
// that old versions stay alongside newer ones. Only a name listed there may come from a core
// release.
func coreApps(root string) ([]coreApp, error) {
	apps, err := readJSON[[]coreApp](filepath.Join(root, "core-apps.json"))
	if err != nil {
		return nil, err
	}
	seen := make(map[coreApp]bool)
	for _, app := range apps {
		if !namePattern.MatchString(app.Name) {
			return nil, fmt.Errorf("core-apps.json: invalid name %q", app.Name)
		}
		if !coreTagPattern.MatchString(app.CoreTag) {
			return nil, fmt.Errorf("core-apps.json: %s: invalid core release tag %q", app.Name, app.CoreTag)
		}
		if seen[app] {
			return nil, fmt.Errorf("core-apps.json: duplicate entry %s for core release %s", app.Name, app.CoreTag)
		}
		seen[app] = true
	}
	if len(apps) == 0 {
		return nil, fmt.Errorf("core-apps.json must list at least one app")
	}
	return apps, nil
}

func coreAppNames(apps []coreApp) []string {
	names := make([]string, 0, len(apps))
	seen := make(map[string]bool)
	for _, app := range apps {
		if !seen[app.Name] {
			seen[app.Name] = true
			names = append(names, app.Name)
		}
	}
	return names
}

func loadSources(root string) ([]releaseSource, []builtinSource, error) {
	// Checked whether or not a release here comes from the core, so that a pull request that
	// breaks the list fails.
	listed, err := coreApps(root)
	if err != nil {
		return nil, nil, err
	}
	apps := coreAppNames(listed)
	releaseDir := filepath.Join(root, "releases")
	if err := filepath.WalkDir(releaseDir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !entry.IsDir() && strings.HasSuffix(entry.Name(), ".sig") {
			return fmt.Errorf("%s: signatures are generated only at publication (签名只在发版时生成)", path)
		}
		return nil
	}); err != nil {
		return nil, nil, err
	}
	names, err := sourceDirs(releaseDir)
	if err != nil {
		return nil, nil, err
	}
	var releases []releaseSource
	for _, name := range names {
		if !namePattern.MatchString(name) {
			return nil, nil, fmt.Errorf("invalid release name %q", name)
		}
		versions, err := sourceDirs(filepath.Join(releaseDir, name))
		if err != nil {
			return nil, nil, err
		}
		for _, version := range versions {
			if !validVersion(version) {
				return nil, nil, fmt.Errorf("invalid release version %s/%s", name, version)
			}
			dir := filepath.Join(releaseDir, name, version)
			release, err := readRelease(dir, name, version, apps)
			if err != nil {
				return nil, nil, fmt.Errorf("%s: %w", dir, err)
			}
			releases = append(releases, release)
		}
	}

	builtinDir := filepath.Join(root, "builtin")
	names, err = sourceDirs(builtinDir)
	if err != nil {
		return nil, nil, err
	}
	var builtins []builtinSource
	for _, name := range names {
		dir := filepath.Join(builtinDir, name)
		entry, err := readBuiltin(dir, name)
		if err != nil {
			return nil, nil, fmt.Errorf("%s: %w", dir, err)
		}
		builtins = append(builtins, entry)
	}
	return releases, builtins, nil
}

func sourceDirs(path string) ([]string, error) {
	entries, err := os.ReadDir(path)
	if err != nil {
		return nil, err
	}
	var dirs []string
	for _, entry := range entries {
		if entry.Name() == ".gitkeep" && entry.Type().IsRegular() {
			continue
		}
		if !entry.IsDir() {
			return nil, fmt.Errorf("%s: expected a directory", filepath.Join(path, entry.Name()))
		}
		dirs = append(dirs, entry.Name())
	}
	return dirs, nil
}

func readRelease(dir, name, version string, apps []string) (releaseSource, error) {
	data, err := os.ReadFile(filepath.Join(dir, "release.json"))
	if err != nil {
		return releaseSource{}, err
	}
	manifest, err := os.ReadFile(filepath.Join(dir, "plugin.json"))
	if err != nil {
		return releaseSource{}, err
	}
	return checkRelease(data, manifest, name, version, apps)
}

// checkRelease checks one release from the bytes of its release.json and plugin.json.
func checkRelease(data, manifest []byte, name, version string, apps []string) (releaseSource, error) {
	if err := checkUniqueJSONKeys(data); err != nil {
		return releaseSource{}, fmt.Errorf("release.json: %w", err)
	}
	var release struct {
		releaseID
		Protocol       string          `json:"protocol"`
		Source         string          `json:"source"`
		Origin         string          `json:"origin"`
		CoreTag        string          `json:"coreTag"`
		ManifestSHA256 string          `json:"manifestSha256"`
		Artifacts      []artifact      `json:"artifacts"`
		App            json.RawMessage `json:"app"`
		FileExtensions json.RawMessage `json:"fileExtensions"`
		NotifyEvents   json.RawMessage `json:"notifyEvents"`
	}
	if err := json.Unmarshal(data, &release); err != nil {
		return releaseSource{}, fmt.Errorf("decode release.json: %w", err)
	}
	if release.Name != name || release.Version != version {
		return releaseSource{}, fmt.Errorf("release.json name and version must match %s/%s", name, version)
	}

	digest := sha256.Sum256(manifest)
	if !strings.EqualFold(release.ManifestSHA256, hex.EncodeToString(digest[:])) {
		return releaseSource{}, fmt.Errorf("plugin.json does not match manifestSha256")
	}
	identity, manifestVersion, err := readManifest(manifest, name)
	if err != nil {
		return releaseSource{}, err
	}
	if manifestVersion != version {
		return releaseSource{}, fmt.Errorf("plugin.json version must match %s", version)
	}
	if _, ok := protocolMinor(release.Protocol); !ok {
		return releaseSource{}, fmt.Errorf("release.json protocol %q is unsupported or invalid", release.Protocol)
	}
	manifestProtocol, err := readManifestProtocol(manifest)
	if err != nil {
		return releaseSource{}, err
	}
	if _, ok := protocolMinor(manifestProtocol); !ok {
		return releaseSource{}, fmt.Errorf("plugin.json protocol %q is unsupported or invalid", manifestProtocol)
	}
	if release.Protocol != manifestProtocol {
		return releaseSource{}, fmt.Errorf("release.json protocol %q must match plugin.json protocol %q", release.Protocol, manifestProtocol)
	}
	if err := checkReleaseMetadata(release.App, release.FileExtensions, release.NotifyEvents, manifest); err != nil {
		return releaseSource{}, err
	}
	if (release.Source != "official" && release.Source != "builtin") || len(release.Artifacts) == 0 {
		return releaseSource{}, fmt.Errorf("invalid release.json source or artifacts")
	}
	if release.Origin != "" || release.CoreTag != "" {
		if release.Origin != originCoreRelease || !coreTagPattern.MatchString(release.CoreTag) ||
			!slices.Contains(apps, name) || release.Source != "builtin" {
			return releaseSource{}, fmt.Errorf("invalid release.json origin: only a bundled app listed in core-apps.json may come from a core release")
		}
	}
	if release.Source == "builtin" && hasApp(manifest) && release.Origin != originCoreRelease {
		return releaseSource{}, fmt.Errorf("a bundled app must be a listed package taken from a core release")
	}
	platforms := make(map[string]bool)
	for _, artifact := range release.Artifacts {
		digest, err := hex.DecodeString(artifact.SHA256)
		if err != nil || len(digest) != sha256.Size || artifact.Platform == "" ||
			platforms[artifact.Platform] || !validArtifactURL(artifact.URL, name, version) {
			return releaseSource{}, fmt.Errorf("invalid artifact for platform %q", artifact.Platform)
		}
		platforms[artifact.Platform] = true
	}
	return releaseSource{
		releaseID: release.releaseID, JSON: data, Manifest: manifest, Identity: identity, Artifacts: release.Artifacts,
		Protocol: release.Protocol, Source: release.Source, Origin: release.Origin, CoreTag: release.CoreTag,
	}, nil
}

func validArtifactURL(rawURL, name, version string) bool {
	address, err := url.Parse(rawURL)
	if err != nil || address.Scheme != "https" || !strings.EqualFold(address.Hostname(), "plugins.lumenlan.com") ||
		(address.Port() != "" && address.Port() != "443") || address.User != nil || address.RawQuery != "" ||
		address.ForceQuery || address.Fragment != "" {
		return false
	}
	filename, ok := strings.CutPrefix(address.Path, "/v1/packages/"+name+"/"+version+"/")
	return ok && filename != "" && filename != "." && filename != ".." && !strings.ContainsAny(filename, "/\\")
}

func readBuiltin(dir, name string) (builtinSource, error) {
	data, err := os.ReadFile(filepath.Join(dir, "plugin.json"))
	if err != nil {
		return builtinSource{}, err
	}
	identity, _, err := readManifest(data, name)
	if err != nil {
		return builtinSource{}, err
	}
	editions, err := readJSON[[]string](filepath.Join(dir, "editions.json"))
	if err != nil {
		return builtinSource{}, err
	}
	if editions == nil {
		return builtinSource{}, fmt.Errorf("editions.json must contain an array")
	}
	seen := make(map[string]bool)
	for _, edition := range editions {
		if (edition != "personal" && edition != "cloud" && edition != "team") || seen[edition] {
			return builtinSource{}, fmt.Errorf("invalid or duplicate edition %q", edition)
		}
		seen[edition] = true
	}
	return builtinSource{Entry: builtinEntry{Name: name, Editions: editions}, Identity: identity}, nil
}

func readManifestProtocol(data []byte) (string, error) {
	var manifest struct {
		Extensions struct {
			Kite struct {
				Protocol *string `json:"protocol"`
			} `json:"com.lumenlan.kite"`
		} `json:"extensions"`
	}
	if err := json.Unmarshal(data, &manifest); err != nil {
		return "", fmt.Errorf("decode plugin.json protocol: %w", err)
	}
	if manifest.Extensions.Kite.Protocol == nil || strings.TrimSpace(*manifest.Extensions.Kite.Protocol) == "" {
		return "", fmt.Errorf("plugin.json protocol is missing")
	}
	return *manifest.Extensions.Kite.Protocol, nil
}

func readManifest(data []byte, name string) (reservedName, string, error) {
	var manifest struct {
		Name       string `json:"name"`
		Version    string `json:"version"`
		Extensions struct {
			Kite struct {
				ToolPrefix string `json:"toolPrefix"`
			} `json:"com.lumenlan.kite"`
		} `json:"extensions"`
	}
	if err := json.Unmarshal(data, &manifest); err != nil {
		return reservedName{}, "", fmt.Errorf("decode plugin.json: %w", err)
	}
	identity := reservedName{Name: manifest.Name, ToolPrefix: manifest.Extensions.Kite.ToolPrefix}
	if !identity.valid() || manifest.Name != name {
		return reservedName{}, "", fmt.Errorf("invalid plugin.json name or toolPrefix for %s", name)
	}
	return identity, manifest.Version, nil
}

// manifestIndexMetadata is what a release's optional index metadata must say about its manifest.
type manifestIndexMetadata struct {
	app            bool
	fileExtensions []string
	notifyEvents   []string
}

// checkReleaseMetadata checks the optional index metadata fields a 1.5 or later release.json may carry.
// An omitted field stays omitted; a present field must agree with the registered manifest.
func checkReleaseMetadata(appRaw, extensionsRaw, eventsRaw, manifestJSON []byte) error {
	if appRaw == nil && extensionsRaw == nil && eventsRaw == nil {
		return nil
	}
	expected, err := readIndexMetadata(manifestJSON)
	if err != nil {
		return fmt.Errorf("read plugin.json index metadata: %w", err)
	}
	if appRaw != nil {
		var app bool
		if err := decodeMetadataValue(appRaw, &app); err != nil {
			return fmt.Errorf("release.json app must be a boolean")
		}
		if app != expected.app {
			return fmt.Errorf("release.json app must match plugin.json (want %t)", expected.app)
		}
	}
	if extensionsRaw != nil {
		var extensions []string
		if err := decodeMetadataValue(extensionsRaw, &extensions); err != nil {
			return fmt.Errorf("release.json fileExtensions must be an array of strings")
		}
		if !slices.Equal(extensions, expected.fileExtensions) {
			return fmt.Errorf("release.json fileExtensions must match app.fileHandlers extensions %v in sorted unique order", expected.fileExtensions)
		}
	}
	if eventsRaw != nil {
		var events []string
		if err := decodeMetadataValue(eventsRaw, &events); err != nil {
			return fmt.Errorf("release.json notifyEvents must be an array of strings")
		}
		if !slices.Equal(events, expected.notifyEvents) {
			return fmt.Errorf("release.json notifyEvents must match notify.events %v", expected.notifyEvents)
		}
	}
	return nil
}

func decodeMetadataValue(raw json.RawMessage, value any) error {
	if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return fmt.Errorf("null is not a value")
	}
	return json.Unmarshal(raw, value)
}

// readIndexMetadata reads the protocol 1.5 and later fields the directory caches about a manifest.
// Before 1.5 the manifest parser drops notify and app.fileHandlers, so they read as empty and
// are not decoded with their 1.5 shapes.
func readIndexMetadata(manifestJSON []byte) (manifestIndexMetadata, error) {
	var head struct {
		Extensions struct {
			Kite struct {
				Protocol string          `json:"protocol"`
				App      json.RawMessage `json:"app"`
				Notify   json.RawMessage `json:"notify"`
			} `json:"com.lumenlan.kite"`
		} `json:"extensions"`
	}
	if err := json.Unmarshal(manifestJSON, &head); err != nil {
		return manifestIndexMetadata{}, err
	}
	meta := manifestIndexMetadata{app: hasApp(manifestJSON)}
	kite := head.Extensions.Kite
	minor, ok := protocolMinor(kite.Protocol)
	if !ok || minor < 5 {
		return meta, nil
	}
	if kite.App != nil && !bytes.Equal(bytes.TrimSpace(kite.App), []byte("null")) {
		var app struct {
			FileHandlers []struct {
				Extensions []string `json:"extensions"`
			} `json:"fileHandlers"`
		}
		if err := json.Unmarshal(kite.App, &app); err != nil {
			return manifestIndexMetadata{}, fmt.Errorf("app: %w", err)
		}
		var extensions []string
		for _, handler := range app.FileHandlers {
			extensions = append(extensions, handler.Extensions...)
		}
		meta.fileExtensions = canonicalList(extensions)
	}
	if kite.Notify != nil && !bytes.Equal(bytes.TrimSpace(kite.Notify), []byte("null")) {
		var notify struct {
			Events []string `json:"events"`
		}
		if err := json.Unmarshal(kite.Notify, &notify); err != nil {
			return manifestIndexMetadata{}, fmt.Errorf("notify: %w", err)
		}
		meta.notifyEvents = slices.Clone(notify.Events)
	}
	return meta, nil
}

func canonicalList(values []string) []string {
	out := slices.Clone(values)
	slices.Sort(out)
	return slices.Compact(out)
}

// protocolMinor returns the minor version of a protocol Kite supports up to 1.6.
// It mirrors the core parser: one-digit major 1, an unsigned minor without leading zero.
func protocolMinor(protocol string) (uint64, bool) {
	match := protocolPattern.FindStringSubmatch(protocol)
	if match == nil || match[1] != "1" {
		return 0, false
	}
	minor, err := strconv.ParseUint(match[2], 10, 64)
	if err != nil || minor > 6 {
		return 0, false
	}
	return minor, true
}

// legacyProtocol is true only for the explicitly supported protocols before 1.5.
func legacyProtocol(protocol string) bool {
	minor, ok := protocolMinor(protocol)
	return ok && minor < 5
}

func checkUniqueJSONKeys(data []byte) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	if err := checkUniqueJSONValue(decoder); err != nil {
		return err
	}
	if _, err := decoder.Token(); err != io.EOF {
		if err == nil {
			return fmt.Errorf("unexpected data after JSON value")
		}
		return err
	}
	return nil
}

func checkUniqueJSONValue(decoder *json.Decoder) error {
	token, err := decoder.Token()
	if err != nil {
		return err
	}
	delim, ok := token.(json.Delim)
	if !ok {
		return nil
	}
	switch delim {
	case '{':
		var keys []string
		for decoder.More() {
			keyToken, err := decoder.Token()
			if err != nil {
				return err
			}
			key, ok := keyToken.(string)
			if !ok {
				return fmt.Errorf("expected JSON object key")
			}
			for _, seen := range keys {
				if strings.EqualFold(seen, key) {
					return fmt.Errorf("duplicate JSON key %q", key)
				}
			}
			keys = append(keys, key)
			if err := checkUniqueJSONValue(decoder); err != nil {
				return err
			}
		}
		end, err := decoder.Token()
		if err != nil {
			return err
		}
		if end != json.Delim('}') {
			return fmt.Errorf("malformed JSON object")
		}
	case '[':
		for decoder.More() {
			if err := checkUniqueJSONValue(decoder); err != nil {
				return err
			}
		}
		end, err := decoder.Token()
		if err != nil {
			return err
		}
		if end != json.Delim(']') {
			return fmt.Errorf("malformed JSON array")
		}
	default:
		return fmt.Errorf("unexpected JSON delimiter %q", delim)
	}
	return nil
}

func validVersion(version string) bool {
	match := versionPattern.FindStringSubmatch(version)
	if len(version) > 64 || match == nil {
		return false
	}
	for id := range strings.SplitSeq(match[5], ".") {
		if len(id) > 1 && id[0] == '0' && strings.Trim(id, "0123456789") == "" {
			return false
		}
	}
	return true
}
