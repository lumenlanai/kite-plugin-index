package main

import (
	"encoding/json"
	"fmt"
	"path"
	"strconv"
	"strings"
)

const maxGuideBytes = 1 << 20

// needsGuide matches the core's Manifest.NeedsGuide: from protocol 1.3 a plugin with tools or an
// app has to tell an agent how to use it, and the core refuses to install one that does not.
func needsGuide(manifestJSON []byte) bool {
	var plugin struct {
		Extensions struct {
			Kite struct {
				Protocol string                     `json:"protocol"`
				Tools    map[string]json.RawMessage `json:"tools"`
			} `json:"com.lumenlan.kite"`
		} `json:"extensions"`
	}
	if json.Unmarshal(manifestJSON, &plugin) != nil {
		return false
	}
	minor, ok := strings.CutPrefix(plugin.Extensions.Kite.Protocol, "1.")
	number, err := strconv.Atoi(minor)
	return ok && err == nil && number >= 3 && (len(plugin.Extensions.Kite.Tools) > 0 || hasApp(manifestJSON))
}

// guideNames lists the package entries the core reads as its guide.
func guideNames(index zipIndex) []string {
	var guides []string
	for name := range index.files {
		if strings.HasPrefix(name, "skills/") && path.Base(name) == "SKILL.md" && strings.Count(name, "/") == 2 {
			guides = append(guides, name)
		}
	}
	return guides
}

// checkGuide requires what the core reads: one non-empty skills/<name>/SKILL.md.
func checkGuide(index zipIndex) error {
	guides := guideNames(index)
	if len(guides) != 1 {
		return fmt.Errorf("protocol 1.3 and later needs one skills/<name>/SKILL.md, the package has %d", len(guides))
	}
	body, err := index.read(guides[0], maxGuideBytes)
	if err != nil {
		return err
	}
	if len(body) == 0 {
		return fmt.Errorf("%s is empty", guides[0])
	}
	return nil
}
