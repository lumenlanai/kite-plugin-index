package main

import (
	"cmp"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/lumenlanai/kite/pluginsdk/manifest"
)

type directory struct {
	GeneratedAt time.Time         `json:"generatedAt"`
	Plugins     []json.RawMessage `json:"plugins"`
	// ProtocolReleases holds, by protocol, the releases that cores up to 0.51 cannot install.
	// Those cores read only Plugins.
	ProtocolReleases map[string][]json.RawMessage `json:"protocolReleases,omitempty"`
	Builtin          []builtinEntry               `json:"builtin"`
	Revoked          []revocation                 `json:"revoked"`
	Reserved         []reservedName               `json:"reserved"`
	// Summaries describes each listed release. It is a separate key so that the release entries,
	// which are immutable once published, stay as they are.
	Summaries []manifest.Summary `json:"summaries,omitempty"`
}

// add lists a release where the cores that can install its protocol look for it.
func (d *directory) add(protocol string, release json.RawMessage) {
	if protocol == "1.0" || protocol == "1.1" {
		d.Plugins = append(d.Plugins, release)
		return
	}
	if d.ProtocolReleases == nil {
		d.ProtocolReleases = make(map[string][]json.RawMessage)
	}
	d.ProtocolReleases[protocol] = append(d.ProtocolReleases[protocol], release)
}

// releases returns every listed release, whichever field holds it.
func (d directory) releases() []json.RawMessage {
	all := slices.Clone(d.Plugins)
	for _, protocol := range slices.Sorted(maps.Keys(d.ProtocolReleases)) {
		all = append(all, d.ProtocolReleases[protocol]...)
	}
	return all
}

type revocation struct {
	Name     string          `json:"name"`
	Versions []string        `json:"versions"`
	Reason   json.RawMessage `json:"reason"`
}

func buildIndex(root, prev, prevSig string, now time.Time) (directory, error) {
	generatedAt := now.UTC().Truncate(time.Millisecond)
	var previous []reservedName
	if prev != "" {
		data, err := readSigned(root, prev, prevSig)
		if err != nil {
			return directory{}, fmt.Errorf("verify previous directory: %w", err)
		}
		previous, err = decodeReserved(data)
		if err != nil {
			return directory{}, fmt.Errorf("previous directory: %w", err)
		}
		var clock struct {
			GeneratedAt time.Time `json:"generatedAt"`
		}
		if err := json.Unmarshal(data, &clock); err != nil {
			return directory{}, fmt.Errorf("previous directory generatedAt: %w", err)
		}
		if clock.GeneratedAt.IsZero() || !generatedAt.After(clock.GeneratedAt) {
			return directory{}, fmt.Errorf("generatedAt %s must be later than previous generatedAt %s",
				generatedAt.Format(time.RFC3339Nano), clock.GeneratedAt.Format(time.RFC3339Nano))
		}
	}
	releases, builtins, err := loadSources(root)
	if err != nil {
		return directory{}, err
	}
	revoked, err := readJSON[[]revocation](filepath.Join(root, "revoked.json"))
	if err != nil {
		return directory{}, err
	}
	if revoked == nil {
		return directory{}, fmt.Errorf("revoked.json must contain an array")
	}

	index := directory{
		GeneratedAt: generatedAt,
		Plugins:     make([]json.RawMessage, 0, len(releases)),
		Builtin:     make([]builtinEntry, 0, len(builtins)),
		Revoked:     revoked,
		Reserved:    make([]reservedName, 0),
	}
	reserved := make(map[reservedName]struct{})
	for _, pair := range previous {
		reserved[pair] = struct{}{}
	}
	for _, release := range releases {
		index.add(release.Protocol, release.JSON)
		reserved[release.Identity] = struct{}{}
	}
	for _, builtin := range builtins {
		index.Builtin = append(index.Builtin, builtin.Entry)
		reserved[builtin.Identity] = struct{}{}
	}
	index.Reserved = slices.AppendSeq(index.Reserved, maps.Keys(reserved))
	slices.SortFunc(index.Reserved, compareReserved)
	if err := checkReserved(previous, index.Reserved); err != nil {
		return directory{}, err
	}
	return index, nil
}

func checkImmutable(root, prev string) error {
	published, err := readPublished(prev)
	if err != nil {
		return err
	}
	releases, _, err := loadSources(root)
	if err != nil {
		return err
	}
	var changes []string
	for _, release := range releases {
		previous := published[release.releaseID]
		if previous == nil {
			continue
		}
		before, err := releaseFields(previous)
		if err != nil {
			return fmt.Errorf("%s in previous directory: %w", release.releaseID, err)
		}
		after, err := releaseFields(release.JSON)
		if err != nil {
			return fmt.Errorf("%s in releases/: %w", release.releaseID, err)
		}
		var fields []string
		changedFields(&fields, "", before, after)
		if len(fields) != 0 {
			slices.Sort(fields)
			changes = append(changes, fmt.Sprintf("%s: %s", release.releaseID, strings.Join(fields, ", ")))
		}
	}
	if len(changes) != 0 {
		return fmt.Errorf("published releases are immutable: %s", strings.Join(changes, "; "))
	}
	return nil
}

func releaseFields(raw json.RawMessage) (map[string]any, error) {
	decoder := json.NewDecoder(strings.NewReader(string(raw)))
	decoder.UseNumber()
	var fields map[string]any
	err := decoder.Decode(&fields)
	return fields, err
}

func changedFields(fields *[]string, prefix string, before, after any) {
	switch old := before.(type) {
	case map[string]any:
		if next, ok := after.(map[string]any); ok {
			for name, value := range old {
				field := name
				if prefix != "" {
					field = prefix + "." + name
				}
				if other, present := next[name]; present {
					changedFields(fields, field, value, other)
				} else {
					*fields = append(*fields, field)
				}
			}
			for name := range next {
				if _, present := old[name]; !present {
					field := name
					if prefix != "" {
						field = prefix + "." + name
					}
					*fields = append(*fields, field)
				}
			}
			return
		}
	case []any:
		if next, ok := after.([]any); ok && len(old) == len(next) {
			for i, value := range old {
				changedFields(fields, fmt.Sprintf("%s[%d]", prefix, i), value, next[i])
			}
			return
		}
	}
	if !reflect.DeepEqual(before, after) {
		*fields = append(*fields, prefix)
	}
}

func compareReserved(a, b reservedName) int {
	return cmp.Or(cmp.Compare(a.Name, b.Name), cmp.Compare(a.ToolPrefix, b.ToolPrefix))
}

func checkReserved(previous, next []reservedName) error {
	current := make(map[reservedName]bool, len(next))
	for _, pair := range next {
		current[pair] = true
	}
	var missing []reservedName
	for _, pair := range previous {
		if !current[pair] {
			missing = append(missing, pair)
			current[pair] = true
		}
	}
	if len(missing) != 0 {
		slices.SortFunc(missing, compareReserved)
		names := make([]string, 0, len(missing))
		for _, pair := range missing {
			names = append(names, fmt.Sprintf("%s/%s", pair.Name, pair.ToolPrefix))
		}
		return fmt.Errorf("reserved entries missing: %s", strings.Join(names, ", "))
	}
	return nil
}

func readReserved(path string) ([]reservedName, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	reserved, err := decodeReserved(data)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return reserved, nil
}

func decodeReserved(data []byte) ([]reservedName, error) {
	var index struct {
		Reserved []reservedName `json:"reserved"`
	}
	if err := json.Unmarshal(data, &index); err != nil {
		return nil, err
	}
	if index.Reserved == nil {
		return nil, fmt.Errorf("reserved must be an array")
	}
	for _, pair := range index.Reserved {
		if !pair.valid() {
			return nil, fmt.Errorf("invalid reserved entry %q/%q", pair.Name, pair.ToolPrefix)
		}
	}
	return index.Reserved, nil
}

func readJSON[T any](path string) (T, error) {
	var value T
	data, err := os.ReadFile(path)
	if err != nil {
		return value, err
	}
	if err := json.Unmarshal(data, &value); err != nil {
		return value, fmt.Errorf("%s: %w", path, err)
	}
	return value, nil
}

func writeJSON(path string, value any) error {
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(data, '\n'), 0644)
}
