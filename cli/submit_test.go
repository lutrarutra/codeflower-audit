package cli

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"testing"
)

// fakeRegistry answers like the registry's /api/uploads and its bucket.
type fakeRegistry struct {
	server   *httptest.Server
	declared map[string]any
	stored   []byte
	calls    []string
}

func newFakeRegistry(t *testing.T) *fakeRegistry {
	t.Helper()
	fake := &fakeRegistry{}
	fake.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fake.calls = append(fake.calls, r.Method+" "+r.URL.Path)
		switch {
		case r.URL.Path == "/api/uploads" && r.Method == http.MethodPost:
			if r.Header.Get("Authorization") != "Bearer cfr_test" {
				w.WriteHeader(http.StatusUnauthorized)
				io.WriteString(w, `{"detail":"Sign in, or pass an API token from Settings"}`)
				return
			}
			json.NewDecoder(r.Body).Decode(&fake.declared)
			json.NewEncoder(w).Encode(map[string]any{
				"id":      "u1",
				"url":     fake.server.URL + "/bucket/uploads/u1.tar.gz?X-Amz-Signature=x",
				"method":  "PUT",
				"headers": map[string]string{"Content-Type": "application/gzip", "Content-Length": "0"},
			})
		case r.URL.Path == "/bucket/uploads/u1.tar.gz" && r.Method == http.MethodPut:
			if r.Header.Get("Content-Type") != "application/gzip" || r.Header.Get("Authorization") != "" {
				w.WriteHeader(http.StatusForbidden)
				return
			}
			fake.stored, _ = io.ReadAll(r.Body)
		case r.URL.Path == "/api/uploads/u1/submit" && r.Method == http.MethodPost:
			io.WriteString(w, `{"id":"a1","status":"pending"}`)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(fake.server.Close)
	return fake
}

func sealedFolder(t *testing.T) string {
	t.Helper()
	folder := filepath.Join(t.TempDir(), "audit-10-1234-example")
	for name, text := range map[string]string{
		"SEAL.json":         `{"seal":1}`,
		"audit.json":        `{"audit":1}`,
		"report/index.html": "<html></html>",
	} {
		path := filepath.Join(folder, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return folder
}

func names(t *testing.T, archive []byte) []string {
	t.Helper()
	zipped, err := gzip.NewReader(bytes.NewReader(archive))
	if err != nil {
		t.Fatal(err)
	}
	reader := tar.NewReader(zipped)
	var found []string
	for {
		header, err := reader.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		found = append(found, header.Name)
	}
	sort.Strings(found)
	return found
}

func TestSubmitUploadsTheFolderUnderItsNameAndSubmitsIt(t *testing.T) {
	fake := newFakeRegistry(t)
	folder := sealedFolder(t)
	var out bytes.Buffer
	err := submit(context.Background(), submission{
		folder: folder, registry: fake.server.URL, token: "cfr_test", out: &out,
		verify: func(string) []string { return nil },
	})
	if err != nil {
		t.Fatalf("submit: %v\n%s", err, out.String())
	}
	want := []string{"POST /api/uploads", "PUT /bucket/uploads/u1.tar.gz", "POST /api/uploads/u1/submit"}
	if strings.Join(fake.calls, ",") != strings.Join(want, ",") {
		t.Fatalf("calls %v", fake.calls)
	}
	digest := sha256.Sum256(fake.stored)
	if fake.declared["sha256"] != hex.EncodeToString(digest[:]) || fake.declared["size_bytes"] != float64(len(fake.stored)) {
		t.Fatalf("declared %v for %d bytes", fake.declared, len(fake.stored))
	}
	got := strings.Join(names(t, fake.stored), ",")
	if got != "audit-10-1234-example/,audit-10-1234-example/SEAL.json,audit-10-1234-example/audit.json,"+
		"audit-10-1234-example/report/,audit-10-1234-example/report/index.html" {
		t.Fatalf("archive holds %s", got)
	}
	if !strings.Contains(out.String(), fake.server.URL+"/audit/a1") {
		t.Fatalf("output %q", out.String())
	}
}

func TestSubmitSendsNothingWhenTheFolderDoesNotVerify(t *testing.T) {
	fake := newFakeRegistry(t)
	var out bytes.Buffer
	err := submit(context.Background(), submission{
		folder: sealedFolder(t), registry: fake.server.URL, token: "cfr_test", out: &out,
		verify: func(string) []string { return []string{"README.md: changed after sealing"} },
	})
	if err == nil || !strings.Contains(out.String(), "changed after sealing") || len(fake.calls) != 0 {
		t.Fatalf("err %v, calls %v, out %q", err, fake.calls, out.String())
	}
}

func TestSubmitSaysWhatTheRegistryRefused(t *testing.T) {
	fake := newFakeRegistry(t)
	err := submit(context.Background(), submission{
		folder: sealedFolder(t), registry: fake.server.URL, token: "cfr_wrong", out: io.Discard,
		verify: func(string) []string { return nil },
	})
	if err == nil || !strings.Contains(err.Error(), "401: Sign in, or pass an API token") {
		t.Fatalf("err %v", err)
	}
}

func TestSubmitRefusesLinks(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlinks need privileges on Windows")
	}
	folder := sealedFolder(t)
	if err := os.Symlink("/etc/passwd", filepath.Join(folder, "passwd")); err != nil {
		t.Fatal(err)
	}
	if err := pack(folder, io.Discard); err == nil || !strings.Contains(err.Error(), "links") {
		t.Fatalf("pack: %v", err)
	}
}

func TestSubmitNeedsARegistryAndAToken(t *testing.T) {
	t.Setenv(registryEnv, "")
	t.Setenv(tokenEnv, "")
	if _, err := run(t, "submit", sealedFolder(t)); err == nil || !strings.Contains(err.Error(), registryEnv) {
		t.Fatalf("no registry: %v", err)
	}
	t.Setenv(registryEnv, "http://127.0.0.1:9")
	if _, err := run(t, "submit", sealedFolder(t)); err == nil || !strings.Contains(err.Error(), tokenEnv) {
		t.Fatalf("no token: %v", err)
	}
}
