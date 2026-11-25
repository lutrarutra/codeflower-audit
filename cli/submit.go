package cli

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"

	audit "github.com/lutrarutra/codeflower-audit"
)

// The registry's address (the site, whose /api the registry serves) and an
// API token from its Settings page. CODEFLOWER_AUDIT_REGISTRY is the same
// variable the gatherer's lookup reads.
const (
	registryEnv = "CODEFLOWER_AUDIT_REGISTRY"
	tokenEnv    = "CODEFLOWER_REGISTRY_TOKEN"
)

func auditSubmitCommand() *cobra.Command {
	var registry string
	command := &cobra.Command{
		Use:   "submit FOLDER",
		Short: "Upload a sealed audit folder to the audit registry",
		Long: `Upload a sealed audit folder to the audit registry, without GitHub. The folder
is verified here first, packed as one .tar.gz under its own name, sent
straight to the registry's storage, and submitted; the registry then runs
verify on it again and lists it under your name.

The registry's address comes from --registry or ` + registryEnv + `, and an
API token (made in the registry's Settings) from ` + tokenEnv + `.`,
		Args: cobra.ExactArgs(1),
		RunE: func(command *cobra.Command, args []string) error {
			if registry == "" {
				registry = os.Getenv(registryEnv)
			}
			if registry == "" {
				return fmt.Errorf("give the registry's address with --registry or %s", registryEnv)
			}
			token := strings.TrimSpace(os.Getenv(tokenEnv))
			if token == "" {
				return fmt.Errorf("set %s to an API token from the registry's Settings", tokenEnv)
			}
			return submit(command.Context(), submission{
				folder:   args[0],
				registry: strings.TrimRight(registry, "/"),
				token:    token,
				out:      command.OutOrStdout(),
				verify:   audit.Verify,
			})
		},
	}
	command.Flags().StringVar(&registry, "registry", "", "the registry's address (default $"+registryEnv+")")
	return command
}

type submission struct {
	folder   string
	registry string
	token    string
	out      io.Writer
	verify   func(string) []string
	client   *http.Client
}

type uploadSlot struct {
	ID      string            `json:"id"`
	URL     string            `json:"url"`
	Method  string            `json:"method"`
	Headers map[string]string `json:"headers"`
}

type submitted struct {
	ID     string `json:"id"`
	Status string `json:"status"`
}

func submit(ctx context.Context, s submission) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if s.client == nil {
		s.client = &http.Client{Timeout: 60 * time.Minute}
	}
	folder, err := filepath.Abs(s.folder)
	if err != nil {
		return err
	}
	if problems := s.verify(folder); len(problems) > 0 {
		printProblems(s.out, "error", problems)
		return fmt.Errorf("%s does not verify, so it was not submitted", s.folder)
	}

	archive, err := os.CreateTemp("", "codeflower-audit-submit-*.tar.gz")
	if err != nil {
		return err
	}
	defer os.Remove(archive.Name())
	defer archive.Close()
	digest := sha256.New()
	if err := pack(folder, io.MultiWriter(archive, digest)); err != nil {
		return fmt.Errorf("packing %s: %w", s.folder, err)
	}
	size, err := archive.Seek(0, io.SeekCurrent)
	if err != nil {
		return err
	}
	fmt.Fprintf(s.out, "Packed %s (%.1f MB)\n", filepath.Base(folder), float64(size)/1e6)

	var slot uploadSlot
	request := map[string]any{"size_bytes": size, "sha256": hex.EncodeToString(digest.Sum(nil))}
	if err := s.api(ctx, "/api/uploads", request, &slot); err != nil {
		return err
	}
	if _, err := archive.Seek(0, io.SeekStart); err != nil {
		return err
	}
	if err := s.put(ctx, slot, archive, size); err != nil {
		return err
	}
	var audit submitted
	if err := s.api(ctx, "/api/uploads/"+slot.ID+"/submit", nil, &audit); err != nil {
		return err
	}
	fmt.Fprintf(s.out, "Submitted: %s/audit/%s\nThe registry verifies it in the background; that page shows the result.\n", s.registry, audit.ID)
	return nil
}

// pack writes folder as a .tar.gz with everything under the folder's own
// name, the one top folder the registry expects. Links and other special
// files are refused, as the registry would refuse them.
func pack(folder string, out io.Writer) error {
	zipped := gzip.NewWriter(out)
	archive := tar.NewWriter(zipped)
	top := filepath.Base(folder)
	err := filepath.WalkDir(folder, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		relative, err := filepath.Rel(folder, path)
		if err != nil {
			return err
		}
		name := filepath.ToSlash(filepath.Join(top, relative))
		info, err := entry.Info()
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() && !info.IsDir() {
			return fmt.Errorf("%s: links and special files cannot be submitted", relative)
		}
		header, err := tar.FileInfoHeader(info, "")
		if err != nil {
			return err
		}
		header.Name = name
		if info.IsDir() {
			header.Name += "/"
		}
		header.Uid, header.Gid, header.Uname, header.Gname = 0, 0, "", ""
		if err := archive.WriteHeader(header); err != nil {
			return err
		}
		if info.IsDir() {
			return nil
		}
		file, err := os.Open(path)
		if err != nil {
			return err
		}
		defer file.Close()
		_, err = io.Copy(archive, file)
		return err
	})
	if err != nil {
		return err
	}
	if err := archive.Close(); err != nil {
		return err
	}
	return zipped.Close()
}

// api POSTs JSON to the registry with the token and decodes the answer.
func (s submission) api(ctx context.Context, path string, body any, into any) error {
	payload := []byte("{}")
	if body != nil {
		var err error
		if payload, err = json.Marshal(body); err != nil {
			return err
		}
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, s.registry+path, bytes.NewReader(payload))
	if err != nil {
		return err
	}
	request.Header.Set("Authorization", "Bearer "+s.token)
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Accept", "application/json")
	response, err := s.client.Do(request)
	if err != nil {
		return fmt.Errorf("the registry could not be reached: %w", err)
	}
	defer response.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(response.Body, 1<<20))
	if response.StatusCode >= 300 {
		return fmt.Errorf("the registry answered %d: %s", response.StatusCode, apiDetail(data))
	}
	if err := json.Unmarshal(data, into); err != nil {
		return fmt.Errorf("the registry's answer is not JSON: %w", err)
	}
	return nil
}

// put sends the archive to the presigned URL, with the headers it was signed for.
func (s submission) put(ctx context.Context, slot uploadSlot, body io.Reader, size int64) error {
	method := slot.Method
	if method == "" {
		method = http.MethodPut
	}
	request, err := http.NewRequestWithContext(ctx, method, slot.URL, body)
	if err != nil {
		return err
	}
	request.ContentLength = size
	for name, value := range slot.Headers {
		if !strings.EqualFold(name, "Content-Length") {
			request.Header.Set(name, value)
		}
	}
	response, err := s.client.Do(request)
	if err != nil {
		return fmt.Errorf("the upload failed: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode >= 300 {
		data, _ := io.ReadAll(io.LimitReader(response.Body, 4096))
		return fmt.Errorf("the upload failed: storage answered %d: %s", response.StatusCode, strings.TrimSpace(string(data)))
	}
	return nil
}

// apiDetail is the message in a FastAPI error body: {"detail": "…"} or
// {"detail": {"message": "…"}}, else the body itself.
func apiDetail(data []byte) string {
	var body struct {
		Detail json.RawMessage `json:"detail"`
	}
	if json.Unmarshal(data, &body) == nil && len(body.Detail) > 0 {
		var text string
		if json.Unmarshal(body.Detail, &text) == nil {
			return text
		}
		var object struct {
			Message string `json:"message"`
		}
		if json.Unmarshal(body.Detail, &object) == nil && object.Message != "" {
			return object.Message
		}
		return string(body.Detail)
	}
	if text := strings.TrimSpace(string(data)); text != "" {
		return text
	}
	return "no details"
}
