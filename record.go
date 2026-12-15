package audit

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"time"
)

// sessionEnv are the variables agents export to their commands with their chat's id.
var sessionEnv = []string{"CLAUDE_CODE_SESSION_ID", "CODEX_THREAD_ID", "ANTIGRAVITY_CONVERSATION_ID"}

var safeSession = regexp.MustCompile(`^[A-Za-z0-9._-]{1,128}$`)

// SessionID is the id of the chat whose agent runs this command, from the
// first of sessionEnv it exports; empty outside such a chat.
func SessionID(getenv func(string) string) string {
	for _, name := range sessionEnv {
		if value := getenv(name); value != "" {
			return value
		}
	}
	return ""
}

// Record writes recorded.json in the audit folder: the chat's agent and model,
// as the bridge records them (CODEFLOWER_SESSION_INFO_DIR, as storyteller reads
// them), and the sandbox's resources (codeflower-doctor --json). Outside a
// sandbox there is nothing to record, and an earlier recorded.json is kept.
func Record(dir string, getenv func(string) string) error {
	recorded := map[string]any{}
	if old, err := os.ReadFile(filepath.Join(dir, RecordedFile)); err == nil {
		_ = json.Unmarshal(old, &recorded)
	}
	changed := false
	if info := sessionInfo(getenv); len(info) > 0 {
		for key, value := range info {
			recorded[key] = value
		}
		changed = true
	}
	if resources := doctorResources(); resources != nil {
		recorded["resources"] = resources
		changed = true
	}
	if !changed {
		return nil
	}
	data, err := Canonical(recorded)
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, RecordedFile), data, 0o644)
}

// sessionInfo is {agent, model} of the chat this command runs for: the one its
// agent names, or else the only one with a turn running.
func sessionInfo(getenv func(string) string) map[string]any {
	directory := getenv("CODEFLOWER_SESSION_INFO_DIR")
	if directory == "" {
		return nil
	}
	session := SessionID(getenv)
	var paths []string
	if session != "" {
		if !safeSession.MatchString(session) {
			return nil
		}
		paths = []string{filepath.Join(directory, session+".json")}
	} else {
		paths, _ = filepath.Glob(filepath.Join(directory, "*.json"))
	}
	var found []map[string]any
	for _, path := range paths {
		data, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		var info map[string]any
		if json.Unmarshal(data, &info) != nil {
			continue
		}
		if session != "" || info["turn"] == true {
			found = append(found, info)
		}
	}
	if len(found) != 1 {
		return nil
	}
	out := map[string]any{}
	for _, key := range []string{"agent", "model"} {
		if value, ok := found[0][key].(string); ok && value != "" {
			out[key] = value
		}
	}
	return out
}

func doctorResources() map[string]any {
	path, err := exec.LookPath("codeflower-doctor")
	if err != nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	output, err := exec.CommandContext(ctx, path, "--json").Output()
	if err != nil {
		return nil
	}
	var resources map[string]any
	if json.Unmarshal(output, &resources) != nil {
		return nil
	}
	return resources
}
