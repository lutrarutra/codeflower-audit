package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func run(t *testing.T, args ...string) (string, error) {
	t.Helper()
	command := New("codeflower-audit", "test", true)
	var out bytes.Buffer
	command.SetOut(&out)
	command.SetErr(&out)
	command.SetArgs(args)
	err := command.Execute()
	return out.String(), err
}

func TestCheckReadsAnAuditFolder(t *testing.T) {
	out, err := run(t, "check", "--dir", filepath.Join("..", "testdata", "good"))
	if err != nil || !strings.Contains(out, "OK: ") {
		t.Fatalf("check: %v\n%s", err, out)
	}
}

func TestGatherCommandsRunTheGatherer(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the gatherer is a script, for the sandbox")
	}
	gather := filepath.Join(t.TempDir(), "codeflower-audit-gather")
	if err := os.WriteFile(gather, []byte("#!/bin/sh\necho \"gather $*\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CODEFLOWER_AUDIT_GATHER", gather)
	out, err := run(t, "init", "10.1234/x", "--force")
	if err != nil || out != "gather init 10.1234/x --force\n" {
		t.Fatalf("init: %v %q", err, out)
	}
}

func TestGatherWithoutTheGathererSaysWhere(t *testing.T) {
	t.Setenv("CODEFLOWER_AUDIT_GATHER", "")
	t.Setenv("PATH", t.TempDir())
	if _, err := run(t, "lookup"); err == nil || !strings.Contains(err.Error(), "sandbox") {
		t.Fatalf("lookup: %v", err)
	}
}
