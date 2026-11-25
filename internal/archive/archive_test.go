package archive

import (
	"archive/tar"
	"compress/gzip"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func pack(t *testing.T, entries map[string]string, extra ...*tar.Header) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "pipeline.tar.gz")
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	compressed := gzip.NewWriter(file)
	writer := tar.NewWriter(compressed)
	for name, body := range entries {
		if err := writer.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: int64(len(body)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		if _, err := writer.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	for _, header := range extra {
		if err := writer.WriteHeader(header); err != nil {
			t.Fatal(err)
		}
	}
	writer.Close()
	compressed.Close()
	file.Close()
	return path
}

func TestUnpackReturnsTheOneFolder(t *testing.T) {
	dir := t.TempDir()
	top, err := Unpack(pack(t, map[string]string{"pipeline/run.sh": "echo", "pipeline/data/x.tsv": "1"}), dir)
	if err != nil {
		t.Fatal(err)
	}
	if top != filepath.Join(dir, "pipeline") {
		t.Errorf("top = %s", top)
	}
	if data, err := os.ReadFile(filepath.Join(top, "data", "x.tsv")); err != nil || string(data) != "1" {
		t.Errorf("x.tsv: %q %v", data, err)
	}
}

func TestUnpackRefusesWhatItShouldNot(t *testing.T) {
	cases := map[string]string{
		"outside": pack(t, map[string]string{"../evil": "x"}),
		"two":     pack(t, map[string]string{"a/x": "1", "b/y": "2"}),
		"link":    pack(t, nil, &tar.Header{Name: "p/link", Linkname: "/etc/passwd", Typeflag: tar.TypeSymlink}),
		"empty":   pack(t, nil),
	}
	for name, path := range cases {
		if _, err := Unpack(path, t.TempDir()); err == nil {
			t.Errorf("%s: unpacked", name)
		}
	}
	if _, err := Unpack(filepath.Join(t.TempDir(), "missing.tar.gz"), t.TempDir()); err == nil || !strings.Contains(err.Error(), "missing") {
		t.Errorf("missing: %v", err)
	}
}
