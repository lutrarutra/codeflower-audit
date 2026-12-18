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

func TestRootsPlanReadsCodeflowerRoots(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("codeflower-roots is the sandbox's")
	}
	dir := t.TempDir()
	write := func(tree string) {
		script := "#!/bin/sh\n[ \"$*\" = \"tree --json\" ] || exit 2\ncat <<'JSON'\n" + tree + "\nJSON\n"
		if err := os.WriteFile(filepath.Join(dir, "codeflower-roots"), []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("CODEFLOWER_ROOTS_COMMAND", filepath.Join(dir, "codeflower-roots"))
	write(`{"ideas":[{"id":1,"title":"Audit","chats":[{"sessionId":"s1"}]}],"errors":[]}`)
	plan, err := rootsPlan()
	if err != nil || !strings.Contains(string(plan), `"Audit"`) || strings.Contains(string(plan), "s1") {
		t.Fatalf("plan %s: %v", plan, err)
	}
	write(`{"ideas":[],"errors":[]}`)
	if plan, err := rootsPlan(); err != nil || plan != nil {
		t.Fatalf("empty: %s %v", plan, err)
	}
	t.Setenv("CODEFLOWER_ROOTS_COMMAND", "")
	t.Setenv("PATH", t.TempDir())
	if plan, err := rootsPlan(); err != nil || plan != nil {
		t.Fatalf("no codeflower-roots: %s %v", plan, err)
	}
}

func TestPublishCommands(t *testing.T) {
	folder := filepath.Join(t.TempDir(), "audit-10-1234-example")
	if err := os.MkdirAll(folder, 0o755); err != nil {
		t.Fatal(err)
	}
	first := publishCommands(folder)
	for _, want := range []string{"git init && git add -A -f . && git commit", "gh repo create cf-audit-10-1234-example --public --source . --push",
		"gh repo edit --add-topic codeflower-audit"} {
		if !strings.Contains(first, want) {
			t.Errorf("first seal: missing %q in\n%s", want, first)
		}
	}
	if err := os.Mkdir(filepath.Join(folder, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	again := publishCommands(folder)
	if strings.Contains(again, "gh repo create") || !strings.Contains(again, "git push") {
		t.Errorf("sealed again: want a commit and a push, got\n%s", again)
	}
}
