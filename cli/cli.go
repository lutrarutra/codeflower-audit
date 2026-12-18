// Package cli is the codeflower-audit command, which the code flower app
// also mounts as `codeflower audit`.
package cli

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"

	audit "github.com/lutrarutra/codeflower-audit"
)

// New is the audit command, named use: codeflower-audit, or audit under the
// code flower app. With gather it also has the sandbox's gathering commands
// (init, text, lookup, compare), which run codeflower-audit-gather.
func New(use, version string, gather bool) *cobra.Command {
	command := &cobra.Command{
		Use:     use,
		Short:   "Check, score, seal and verify paper audits",
		Version: version,
		Long: `Paper audits record how much of a published paper's results reproduce, and how
hard that was. An agent in a code flower sandbox gathers the facts with the
codeflower-audit skill (in audit/ in the workspace); these commands decide
everything else, the same way wherever they run: in the sandbox, on your
computer and in the registry.

  check   validate the facts against the rubric's vocabularies and rules
  score   derive the scores with the rubric and write audit.json
  review  start or record the auditor's review before sealing
  seal    check the deliverables, assemble the public folder and stamp it
  verify  check a sealed folder: hashes, scores, report and transcript
  submit  upload a sealed folder to the audit registry

In the sandbox, codeflower-audit init, text, lookup and compare gather the
facts (they run codeflower-audit-gather, which needs Python and the network).

The agent never writes a score: it records facts on fixed scales, and score
derives the numbers. A sealed folder is published unchanged, with submit or
in a GitHub repository; any edit breaks the seal, which verify reports.`,
		SilenceUsage:  true,
		SilenceErrors: true,
	}
	command.AddCommand(
		auditCheckCommand(), auditScoreCommand(), auditReviewCommand(), auditSealCommand(), auditVerifyCommand(),
		auditSubmitCommand(),
	)
	if gather {
		for _, name := range []string{"init", "text", "lookup", "compare"} {
			command.AddCommand(gatherCommand(name))
		}
	}
	return command
}

// gatherCommand passes a gathering command to codeflower-audit-gather:
// CODEFLOWER_AUDIT_GATHER, else the one next to this executable, else on PATH.
func gatherCommand(name string) *cobra.Command {
	return &cobra.Command{
		Use:                name,
		Short:              "Gather the audit's facts: " + name + " (in the sandbox; see codeflower-audit " + name + " --help)",
		DisableFlagParsing: true,
		RunE: func(command *cobra.Command, args []string) error {
			gather := os.Getenv("CODEFLOWER_AUDIT_GATHER")
			if gather == "" {
				if self, err := os.Executable(); err == nil {
					if next := filepath.Join(filepath.Dir(self), "codeflower-audit-gather"); fileExists(next) {
						gather = next
					}
				}
			}
			if gather == "" {
				found, err := exec.LookPath("codeflower-audit-gather")
				if err != nil {
					return fmt.Errorf("%s gathers in the code flower sandbox: codeflower-audit-gather is not installed here", name)
				}
				gather = found
			}
			run := exec.Command(gather, append([]string{name}, args...)...)
			run.Stdin, run.Stdout, run.Stderr = os.Stdin, command.OutOrStdout(), command.ErrOrStderr()
			return run.Run()
		},
	}
}

func fileExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

func auditDirFlag(command *cobra.Command, dir *string) {
	command.Flags().StringVar(dir, "dir", "audit", "the audit folder (paper.yaml, targets.yaml, consistency.yaml)")
}

func printProblems(out io.Writer, kind string, problems []string) {
	for _, problem := range problems {
		fmt.Fprintf(out, "%s: %s\n", kind, problem)
	}
}

func auditCheckCommand() *cobra.Command {
	var dir string
	var final bool
	command := &cobra.Command{
		Use:   "check",
		Short: "Validate an audit's facts",
		Long: `Validate paper.yaml, targets.yaml and consistency.yaml against the rubric. Without
--final, undecided outcomes and reviews are warnings; with --final everything
must be decided and audit.json current, as seal requires, and:

  the report  is final, its scorecard, findings, reproduced results and
              comparison with other audits are drawn from this audit.json, it
              has a summary, a section for every result that differs and names
              every skipped one, it is safe (UTF-8, only storyteller's scripts,
              nothing loaded from outside the file), and its PDF (beside it,
              from storyteller pdf) was printed after its last change
  the pipeline  is packed, every parameter in its workflow/config.yaml has a
              comment saying where it comes from, and every result a target
              gives as evidence is one it writes (expected/checksums.tsv)
  the plan    in Roots, where codeflower-roots is here: no line of work is
              still active or blocked, and the report shows the plan
  the review  before sealing is recorded (codeflower-audit review): every item
              of its checklist has a status, and audit.json, the report and
              the pipeline archive have not changed since

Warnings do not stop a seal, but each is a question to answer first: an exact
or close outcome its values do not support, a reported value with nothing
reproduced under its name, an assumption no result relies on, a revision or
dissent not recorded as an intervention.`,
		Args: cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			facts, err := audit.Load(dir)
			if err != nil {
				return err
			}
			problems := audit.Validate(facts, final)
			out := command.OutOrStdout()
			if final {
				problems.Errors = append(problems.Errors, audit.FinalProblems(dir, facts)...)
				// seal reads the plan the same way; where Roots is not (the user's computer), it is not checked.
				if plan, err := rootsPlan(); err != nil {
					problems.Warnings = append(problems.Warnings, err.Error())
				} else {
					problems.Errors = append(problems.Errors, audit.PlanProblems(facts, plan)...)
				}
			}
			printProblems(out, "warning", problems.Warnings)
			printProblems(out, "error", problems.Errors)
			if len(problems.Errors) > 0 {
				return fmt.Errorf("%d error(s)", len(problems.Errors))
			}
			fmt.Fprintf(out, "OK: %d targets", len(facts.Targets))
			if len(problems.Warnings) > 0 {
				fmt.Fprintf(out, ", %d warning(s)", len(problems.Warnings))
			}
			fmt.Fprintln(out)
			return nil
		},
	}
	auditDirFlag(command, &dir)
	command.Flags().BoolVar(&final, "final", false, "everything must be decided, scored, in the report and packed")
	return command
}

func auditScoreCommand() *cobra.Command {
	var dir string
	command := &cobra.Command{
		Use:   "score",
		Short: "Derive the scores and write audit.json",
		Long: `Derive every score from the audit's facts with the rubric and write audit.json:
the facts as recorded, the scores, and the scorecard's rows with what each value
means. The same facts always give the same bytes.`,
		Args: cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			out := command.OutOrStdout()
			card, warnings, err := audit.Score(dir)
			if err != nil {
				printProblems(out, "error", warnings)
				return err
			}
			printProblems(out, "warning", warnings)
			data, _ := os.ReadFile(filepath.Join(dir, audit.AuditFile))
			scores := card["scores"].(map[string]any)
			fmt.Fprintf(out, "Wrote %s (sha256 %s)\n  %s\n", filepath.Join(dir, audit.AuditFile), audit.Mark(data), scores["headline"])
			fmt.Fprintln(out, "  Now redraw the report's scorecard and findings (add_scorecard, add_findings), finalize the report and print it (storyteller pdf).")
			return nil
		},
	}
	auditDirFlag(command, &dir)
	return command
}

func auditReviewCommand() *cobra.Command {
	var dir string
	command := &cobra.Command{
		Use:   "review",
		Short: "Start or record the review before sealing",
		Long: `The auditor reviews a finished audit before sealing it: what no program can
decide, such as whether the summary says what the results show. This command
keeps the record of that review, pre-seal.yaml in the audit folder, which seal
requires.

The first run writes the checklist: one item per thing to check, each with
what it asks (the codeflower-audit skill's references/pre-seal.md says how).
Give every item a status there: ok, fixed (with a note: what you fixed) or n/a
(with a note: why it does not apply). Run it again when all have one: if the
audit is otherwise ready to seal, it records which audit.json, report and
pipeline archive were reviewed. When one of them changes afterwards, check
again what the change touches and run it once more.

The record is sealed with the audit, in provenance/session.json.`,
		Args: cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			out := command.OutOrStdout()
			result, err := audit.Review(dir, time.Now())
			if err != nil {
				return err
			}
			switch {
			case result.Started:
				fmt.Fprintf(out, "Wrote %s: %d items to check before sealing.\n", result.Path, result.Items)
				fmt.Fprintln(out, "  Go through them with the skill's references/pre-seal.md, give each a status (ok, fixed, n/a),")
				fmt.Fprintln(out, "  then run `codeflower-audit review` again to record the review.")
			case result.Recorded:
				fmt.Fprintf(out, "Recorded the review in %s: %d items, of this audit.json, report and pipeline archive.\n", result.Path, result.Items)
				fmt.Fprintln(out, "  Tell the user what it found and fixed. If any of the three changes before sealing, review again.")
			default:
				printProblems(out, "error", result.Problems)
				return fmt.Errorf("the review is not recorded: %d problem(s)", len(result.Problems))
			}
			return nil
		},
	}
	auditDirFlag(command, &dir)
	return command
}

func auditSealCommand() *cobra.Command {
	var dir, out string
	var noTranscript, noRoots bool
	command := &cobra.Command{
		Use:   "seal",
		Short: "Assemble an audit's public folder and stamp it",
		Long: `Check everything check --final checks, then assemble audit-SLUG/ in the output
folder: README.md, audit.json, targets.tsv, report/index.html and
report/report.pdf (the report printed), the pipeline
(pipeline/ and pipeline.tar.gz), provenance/ (session.json with the review
before sealing, and the chat's transcript, which the code flower worker
supplies, redacted) and SEAL.json, the
sha256 of every file. Run it in the sandbox the audit was made in. Sealing again
replaces the folder; the new seal names the one it replaces.`,
		Args: cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			writer := command.OutOrStdout()
			var transcript []byte
			if !noTranscript {
				sessionID := audit.SessionID(os.Getenv)
				var err error
				transcript, err = audit.Transcript(os.Getenv("CODEFLOWER_SHOW_SOCKET"), os.Getenv("CODEFLOWER_AGENT_NAME"), sessionID)
				if err != nil {
					return err
				}
			}
			if out == "" {
				out = defaultAuditOutput()
			}
			var plan []byte
			if !noRoots {
				var err error
				if plan, err = rootsPlan(); err != nil {
					return err
				}
			}
			image := map[string]any{}
			for key, variable := range map[string]string{"ref": "CODEFLOWER_IMAGE_REF", "digest": "CODEFLOWER_IMAGE_DIGEST", "id": "CODEFLOWER_IMAGE_ID"} {
				if value := os.Getenv(variable); value != "" {
					image[key] = value
				}
			}
			folder, seal, err := audit.Seal(dir, audit.SealOptions{Out: out, Transcript: transcript, Roots: plan, Image: image, Now: time.Now()})
			var problems *audit.ProblemsError
			if errors.As(err, &problems) {
				printProblems(writer, "error", problems.Problems)
			}
			if err != nil {
				return err
			}
			fmt.Fprintf(writer, "Sealed %s (root %s)\n", folder, seal["root"].(string)[:16])
			if transcript == nil {
				fmt.Fprintln(writer, "  warning: sealed without the chat's transcript; the registry trusts such audits less")
			}
			if plan == nil && !noRoots {
				fmt.Fprintln(writer, "  note: sealed without a plan (no ideas in Roots, or codeflower-roots is not here)")
			}
			fmt.Fprint(writer, publishCommands(folder))
			return nil
		},
	}
	auditDirFlag(command, &dir)
	command.Flags().StringVar(&out, "out", "", "where to write audit-SLUG/ (default: the sandbox's one output folder, else here)")
	command.Flags().BoolVar(&noTranscript, "no-transcript", false, "seal without the chat's transcript (trusted less)")
	command.Flags().BoolVar(&noRoots, "no-roots", false, "seal without the plan kept in Roots")
	return command
}

// rootsPlan is the project's map of ideas for the seal, from
// `codeflower-roots tree --json` (CODEFLOWER_ROOTS_COMMAND overrides the
// command); nil when the command is not here or the map has no ideas.
func rootsPlan() ([]byte, error) {
	command := os.Getenv("CODEFLOWER_ROOTS_COMMAND")
	if command == "" {
		found, err := exec.LookPath("codeflower-roots")
		if err != nil {
			return nil, nil
		}
		command = found
	}
	raw, err := exec.Command(command, "tree", "--json").Output()
	if err != nil {
		return nil, fmt.Errorf("reading the plan with codeflower-roots tree --json: %w (seal --no-roots seals without it)", err)
	}
	return audit.RootsPlan(raw)
}

// defaultAuditOutput is the sandbox's output folder when exactly one is mounted, else the current folder.
func defaultAuditOutput() string {
	entries, err := os.ReadDir("/data/output")
	if err == nil {
		var folders []string
		for _, entry := range entries {
			if entry.IsDir() {
				folders = append(folders, filepath.Join("/data/output", entry.Name()))
			}
		}
		if len(folders) == 1 {
			return folders[0]
		}
	}
	return "."
}

func auditVerifyCommand() *cobra.Command {
	command := &cobra.Command{
		Use:   "verify [FOLDER]",
		Short: "Check a sealed audit folder",
		Long: `Check a sealed audit folder (a clone of its GitHub repository): that every file
matches SEAL.json, that audit.json's scores follow from its facts with the
rubric, that targets.tsv and the report's scorecard come from this audit.json,
that the report runs no code of its own and loads nothing from outside, that
a seal 2 folder has the report's PDF (seal 1 folders, from before, have only
the HTML), and that every revised or disputed outcome appears in the transcript.`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(command *cobra.Command, args []string) error {
			folder := "."
			if len(args) == 1 {
				folder = args[0]
			}
			problems := audit.Verify(folder)
			out := command.OutOrStdout()
			printProblems(out, "error", problems)
			if len(problems) > 0 {
				return fmt.Errorf("%s does not verify", folder)
			}
			fmt.Fprintf(out, "OK: %s matches its seal; the scores follow from the facts\n", folder)
			return nil
		},
	}
	return command
}

// publishCommands says how to push a sealed folder unchanged to GitHub: .git is
// not sealed, so a commit leaves the seal intact. -f adds what a .gitignore in
// the folder hides (a pipeline's results/), since every sealed file must be there. A folder sealed again keeps
// the .git of the previous seal, and then a commit and a push are enough.
func publishCommands(folder string) string {
	var b strings.Builder
	b.WriteString("  Publish it unchanged (.git is not sealed; any other edit breaks the seal). From the folder:\n")
	fmt.Fprintf(&b, "    cd %s\n", folder)
	if _, err := os.Stat(filepath.Join(folder, ".git")); err == nil {
		b.WriteString("    git add -A -f . && git commit -m \"Seal again\" && git push\n")
	} else {
		b.WriteString("    git init && git add -A -f . && git commit -m \"Sealed audit\"\n")
		fmt.Fprintf(&b, "    gh repo create cf-%s --public --source . --push\n", filepath.Base(folder))
		b.WriteString("    gh repo edit --add-topic codeflower-audit\n")
	}
	b.WriteString("  or upload it to the audit registry: codeflower-audit submit .\n")
	b.WriteString("  To change the audit, reopen it and seal it again.\n")
	return b.String()
}
