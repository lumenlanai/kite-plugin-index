package main

import (
	"archive/zip"
	"bytes"
	"fmt"
	"io"
)

// zipIndex lists a package's entries once, so every checked path maps to exactly one entry.
// A package digest covers the whole archive, which can hold two entries under one name.
type zipIndex struct {
	files      map[string]*zip.File
	duplicated map[string]bool
}

func newZipIndex(body []byte) (zipIndex, error) {
	pkg, err := zip.NewReader(bytes.NewReader(body), int64(len(body)))
	if err != nil {
		return zipIndex{}, err
	}
	index := zipIndex{files: make(map[string]*zip.File, len(pkg.File)), duplicated: make(map[string]bool)}
	for _, file := range pkg.File {
		if _, seen := index.files[file.Name]; seen {
			index.duplicated[file.Name] = true
			continue
		}
		index.files[file.Name] = file
	}
	return index, nil
}

// read returns one entry, refusing a name that appears more than once before reading anything.
func (z zipIndex) read(name string, limit int64) ([]byte, error) {
	if z.duplicated[name] {
		return nil, fmt.Errorf("package has more than one %s", name)
	}
	file := z.files[name]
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
