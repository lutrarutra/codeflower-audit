// Command codeflower-audit checks, scores, seals and verifies paper audits,
// the same way wherever it runs: in the code flower sandbox, on the user's
// computer and in the registry. In the sandbox it also passes the agent's
// gathering commands (init, text, lookup, compare) to codeflower-audit-gather.
package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime/debug"

	"github.com/lutrarutra/codeflower-audit/cli"
)

// version is set at build time (-ldflags "-X main.version=..."); go install
// reports the module's version instead.
var version = ""

func versionString() string {
	if version != "" {
		return version
	}
	if info, ok := debug.ReadBuildInfo(); ok && info.Main.Version != "" {
		return info.Main.Version
	}
	return "dev"
}

func main() {
	if err := cli.New("codeflower-audit", versionString(), true).Execute(); err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			os.Exit(exit.ExitCode())
		}
		fmt.Fprintln(os.Stderr, "codeflower-audit:", err)
		os.Exit(1)
	}
}
