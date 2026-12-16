package main

import (
	"cmp"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

type directory struct {
	GeneratedAt time.Time         `json:"generatedAt"`
	Plugins     []json.RawMessage `json:"plugins"`
	Builtin     []builtinEntry    `json:"builtin"`
	Revoked     []revocation      `json:"revoked"`
	Reserved    []reservedName    `json:"reserved"`
}

type revocation struct {
	Name     string          `json:"name"`
	Versions []string        `json:"versions"`
	Reason   json.RawMessage `json:"reason"`
}

func buildIndex(root, prev, prevSig string) (directory, error) {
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
		GeneratedAt: time.Now().UTC(),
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
		index.Plugins = append(index.Plugins, release.JSON)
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
