package main

import (
	"archive/zip"
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"path"
	"strings"
	"time"

	"github.com/lumenlanai/kite/pluginsdk/manifest"
)

const maxPackageBytes = 20 << 20

type packageFetcher struct {
	baseURL string
	// apiURL serves release metadata (https://api.github.com for the real GitHub).
	apiURL string
	client *http.Client
}

func newPackageFetcher(baseURL string) packageFetcher {
	apiURL := baseURL
	if baseURL == "https://github.com" {
		apiURL = "https://api.github.com"
	}
	return packageFetcher{baseURL: baseURL, apiURL: apiURL, client: &http.Client{
		Timeout: 60 * time.Second,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 10 || req.URL.Scheme != via[0].URL.Scheme {
				return fmt.Errorf("unexpected package redirect")
			}
			return nil
		},
	}}
}

func (a artifact) filename() (string, error) {
	address, err := url.Parse(a.URL)
	if err != nil {
		return "", err
	}
	return path.Base(address.Path), nil
}

// packageAddress is where a release's package is published: its own plugin repository, or the
// core repository release for the bundled package that comes from there.
func (r releaseSource) packageAddress(baseURL, filename string) string {
	if r.Origin == originCoreRelease {
		return baseURL + "/" + coreRepository + "/releases/download/" + url.PathEscape(r.CoreTag) + "/" + url.PathEscape(filename)
	}
	return baseURL + "/lumenlanai/kite-plugin-" + url.PathEscape(r.Name) +
		"/releases/download/v" + url.PathEscape(r.Version) + "/" + url.PathEscape(filename)
}

func (f packageFetcher) fetchPackage(release releaseSource, a artifact) ([]byte, error) {
	filename, err := a.filename()
	if err != nil {
		return nil, err
	}
	return f.download(release.packageAddress(f.baseURL, filename), a.SHA256)
}

// getJSON reads a small GitHub API document.
func (f packageFetcher) getJSON(address string, value any) error {
	request, err := http.NewRequest(http.MethodGet, address, nil)
	if err != nil {
		return err
	}
	request.Header.Set("Accept", "application/vnd.github+json")
	response, err := f.client.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("%s returned HTTP %d", address, response.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, maxPackageJSONBytes+1))
	if err != nil {
		return err
	}
	if len(data) > maxPackageJSONBytes {
		return fmt.Errorf("%s is too large", address)
	}
	return json.Unmarshal(data, value)
}

// download fetches an address with the package size limit and, when sha256 is not empty, checks its digest.
func (f packageFetcher) download(address, sha string) ([]byte, error) {
	response, err := f.client.Get(address)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("download returned HTTP %d", response.StatusCode)
	}
	if response.ContentLength > maxPackageBytes {
		return nil, fmt.Errorf("package exceeds 20 MiB")
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, maxPackageBytes+1))
	if err != nil {
		return nil, err
	}
	if len(body) > maxPackageBytes {
		return nil, fmt.Errorf("package exceeds 20 MiB")
	}
	if digest := sha256.Sum256(body); sha != "" && !strings.EqualFold(fmt.Sprintf("%x", digest), sha) {
		return nil, fmt.Errorf("package sha256 does not match %s", sha)
	}
	return body, nil
}

func readPublished(prev string) (map[releaseID]json.RawMessage, error) {
	index, err := readJSON[directory](prev)
	if err != nil {
		return nil, err
	}
	if index.Plugins == nil {
		return nil, fmt.Errorf("%s: plugins must be an array", prev)
	}
	published := make(map[releaseID]json.RawMessage, len(index.Plugins))
	for _, raw := range index.Plugins {
		var id releaseID
		if err := json.Unmarshal(raw, &id); err != nil {
			return nil, fmt.Errorf("%s: decode published release: %w", prev, err)
		}
		if !namePattern.MatchString(id.Name) || !validVersion(id.Version) || published[id] != nil {
			return nil, fmt.Errorf("%s: invalid or duplicate published release %q", prev, id.String())
		}
		published[id] = raw
	}
	return published, nil
}

func readAdded(input io.Reader) (map[releaseID]bool, error) {
	added := make(map[releaseID]bool)
	scanner := bufio.NewScanner(input)
	for scanner.Scan() {
		name, version, ok := strings.Cut(scanner.Text(), "/")
		if !ok || !namePattern.MatchString(name) || !validVersion(version) {
			return nil, fmt.Errorf("invalid added release %q", scanner.Text())
		}
		added[releaseID{Name: name, Version: version}] = true
	}
	return added, scanner.Err()
}

func addedReleases(root, prev string) ([]releaseSource, error) {
	releases, _, err := loadSources(root)
	if err != nil || prev == "" {
		return releases, err
	}
	published, err := readPublished(prev)
	if err != nil {
		return nil, err
	}
	added := make([]releaseSource, 0, len(releases))
	for _, release := range releases {
		if published[release.releaseID] == nil {
			added = append(added, release)
		}
	}
	return added, nil
}

func (f packageFetcher) checkIcons(releases []releaseSource) error {
	for _, release := range releases {
		var reference map[string][]byte
		for _, artifact := range release.Artifacts {
			body, err := f.fetchPackage(release, artifact)
			if err != nil {
				return fmt.Errorf("%s (%s): %w", release.releaseID, artifact.Platform, err)
			}
			icons, err := packageIcons(body)
			if err != nil {
				return fmt.Errorf("%s (%s): %w", release.releaseID, artifact.Platform, err)
			}
			if reference == nil {
				reference = icons
			} else if !maps.EqualFunc(reference, icons, bytes.Equal) {
				return fmt.Errorf("%s (%s): icons differ across platforms", release.releaseID, artifact.Platform)
			}
		}
	}
	return nil
}

func packageIcons(body []byte) (map[string][]byte, error) {
	pkg, err := zip.NewReader(bytes.NewReader(body), int64(len(body)))
	if err != nil {
		return nil, err
	}
	icons := make(map[string][]byte)
	for _, file := range pkg.File {
		switch file.Name {
		case "assets/icon.png", "assets/icon.svg":
			if icons[file.Name] != nil || !file.Mode().IsRegular() || file.UncompressedSize64 > manifest.MaxIconBytes {
				return nil, fmt.Errorf("invalid or duplicate %s", file.Name)
			}
			stream, err := file.Open()
			if err != nil {
				return nil, fmt.Errorf("%s: %w", file.Name, err)
			}
			data, err := io.ReadAll(io.LimitReader(stream, manifest.MaxIconBytes+1))
			stream.Close()
			if err != nil {
				return nil, fmt.Errorf("%s: %w", file.Name, err)
			}
			if _, ok := manifest.SelectIcon(map[string][]byte{file.Name: data}); !ok {
				return nil, fmt.Errorf("invalid %s", file.Name)
			}
			icons[file.Name] = data
		case "assets/":
			if !file.FileInfo().IsDir() {
				return nil, fmt.Errorf("assets/ must be a directory")
			}
		default:
			if file.Name == "assets" || strings.HasPrefix(file.Name, "assets/") {
				return nil, fmt.Errorf("unexpected asset %q", file.Name)
			}
		}
	}
	if len(icons) != 0 && icons["assets/icon.png"] == nil {
		return nil, fmt.Errorf("assets/icon.png is required when the package has an icon")
	}
	return icons, nil
}
