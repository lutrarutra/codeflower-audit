// Package archive unpacks the pipeline archives that codeflower-repro packs,
// for the seal. It reads the same format as codeflower-app's
// internal/reproduce, which owns it (`codeflower reproduce`); keep the two
// refusing the same entries.
package archive

import (
	"archive/tar"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// Unpack extracts a .tar.gz archive into dir and returns the pipeline folder
// in it (its one top-level folder). Entries that would land outside dir, links
// and devices are refused.
func Unpack(archive, dir string) (string, error) {
	file, err := os.Open(archive)
	if err != nil {
		return "", err
	}
	defer file.Close()
	compressed, err := gzip.NewReader(file)
	if err != nil {
		return "", fmt.Errorf("%s is not a .tar.gz archive: %w", archive, err)
	}
	defer compressed.Close()
	reader := tar.NewReader(compressed)
	top := ""
	for {
		header, err := reader.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return "", fmt.Errorf("%s: %w", archive, err)
		}
		name := path.Clean(strings.TrimPrefix(header.Name, "./"))
		if name == "." || path.IsAbs(name) || name == ".." || strings.HasPrefix(name, "../") {
			return "", fmt.Errorf("%s holds %q, outside its folder", archive, header.Name)
		}
		first, _, _ := strings.Cut(name, "/")
		if top == "" {
			top = first
		} else if first != top {
			return "", fmt.Errorf("%s holds more than one folder (%s and %s)", archive, top, first)
		}
		target := filepath.Join(dir, filepath.FromSlash(name))
		switch header.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(target, 0o755); err != nil {
				return "", err
			}
		case tar.TypeReg:
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return "", err
			}
			mode := os.FileMode(0o644)
			if header.Mode&0o111 != 0 {
				mode = 0o755
			}
			out, err := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
			if err != nil {
				return "", err
			}
			_, err = io.Copy(out, reader)
			if closeErr := out.Close(); err == nil {
				err = closeErr
			}
			if err != nil {
				return "", err
			}
		default:
			return "", fmt.Errorf("%s holds %q, which is not a file or folder", archive, header.Name)
		}
	}
	if top == "" {
		return "", fmt.Errorf("%s is empty", archive)
	}
	return filepath.Join(dir, top), nil
}

// ReadFiles reads files of the pipeline folder in a .tar.gz archive without
// unpacking it: names are relative to that folder ("workflow/config.yaml").
// A file that is not there, or larger than limit bytes, is left out.
func ReadFiles(archive string, limit int64, names ...string) (map[string][]byte, error) {
	file, err := os.Open(archive)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	compressed, err := gzip.NewReader(file)
	if err != nil {
		return nil, fmt.Errorf("%s is not a .tar.gz archive: %w", archive, err)
	}
	defer compressed.Close()
	reader := tar.NewReader(compressed)
	found := map[string][]byte{}
	for len(found) < len(names) {
		header, err := reader.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("%s: %w", archive, err)
		}
		_, inside, _ := strings.Cut(path.Clean(strings.TrimPrefix(header.Name, "./")), "/")
		if header.Typeflag != tar.TypeReg || header.Size > limit {
			continue
		}
		for _, name := range names {
			if inside == name {
				data, err := io.ReadAll(io.LimitReader(reader, limit))
				if err != nil {
					return nil, fmt.Errorf("%s: %w", archive, err)
				}
				found[name] = data
			}
		}
	}
	return found, nil
}
