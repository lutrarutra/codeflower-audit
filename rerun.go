package audit

import (
	"bytes"
	"encoding/csv"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"go.yaml.in/yaml/v3"

	tarball "github.com/lutrarutra/codeflower-audit/internal/archive"
)

// The README's "How to rerun", written by seal from the pipeline it seals
// (its codeflower-repro.yaml and data/manifest.tsv) and the facts, so it says
// what the archive holds and nobody writes it by hand. And what verify checks
// from seal 3 on: pipeline/ is the archive unpacked, and every value in
// audit.json is the one the pipeline wrote (values.go).

// dataInput is a row of a pipeline's data/manifest.tsv.
type dataInput struct {
	path, url, sha256, source, manual string
	size                              int64
}

// readInputs reads a pipeline's data/manifest.tsv (as codeflower-repro writes
// it with Python's csv module: tab separated, a field with a quote quoted).
func readInputs(pipeline string) []dataInput {
	data, err := os.ReadFile(filepath.Join(pipeline, "data", "manifest.tsv"))
	if err != nil {
		return nil
	}
	reader := csv.NewReader(bytes.NewReader(data))
	reader.Comma, reader.FieldsPerRecord, reader.LazyQuotes = '\t', -1, true
	rows, err := reader.ReadAll()
	if err != nil || len(rows) < 2 {
		return nil
	}
	column := map[string]int{}
	for i, name := range rows[0] {
		column[strings.TrimSpace(name)] = i
	}
	var inputs []dataInput
	for _, row := range rows[1:] {
		get := func(name string) string {
			if i, ok := column[name]; ok && i < len(row) {
				return strings.TrimSpace(row[i])
			}
			return ""
		}
		input := dataInput{path: get("path"), url: get("url"), sha256: get("sha256"), source: get("source"), manual: get("manual")}
		fmt.Sscan(get("size"), &input.size)
		if input.path != "" {
			inputs = append(inputs, input)
		}
	}
	return inputs
}

func humanBytes(size int64) string {
	switch {
	case size <= 0:
		return ""
	case size < 1<<20:
		return fmt.Sprintf("%.0f kB", float64(size)/1024)
	case size < 1<<30:
		return fmt.Sprintf("%.1f MB", float64(size)/(1<<20))
	default:
		return fmt.Sprintf("%.1f GB", float64(size)/(1<<30))
	}
}

func humanDuration(seconds float64) string {
	switch {
	case seconds < 90:
		return fmt.Sprintf("%.0f s", seconds)
	case seconds < 90*60:
		return fmt.Sprintf("%.0f min", seconds/60)
	default:
		return fmt.Sprintf("%.1f h", seconds/3600)
	}
}

// rerunSection is the README's "How to rerun" for the pipeline folder in a
// sealed audit; empty when it holds no pipeline.
func rerunSection(card map[string]any, pipeline string) string {
	raw, err := os.ReadFile(filepath.Join(pipeline, "codeflower-repro.yaml"))
	if err != nil {
		return ""
	}
	var manifest map[string]any
	if yaml.Unmarshal(raw, &manifest) != nil {
		manifest = map[string]any{}
	}
	manifest, _ = normalize(manifest).(map[string]any)
	inputs := readInputs(pipeline)
	var byHand []dataInput
	for _, input := range inputs {
		if input.manual != "" {
			if _, err := os.Stat(filepath.Join(pipeline, filepath.FromSlash(input.path))); err != nil {
				byHand = append(byHand, input)
			}
		}
	}
	cell := func(value string) string { return strings.ReplaceAll(strings.ReplaceAll(value, "|", "\\|"), "\n", " ") }

	var b strings.Builder
	b.WriteString("\n## How to rerun\n\n")
	b.WriteString("What the audit ran is the Snakemake pipeline in `pipeline/` (packed as `pipeline.tar.gz`): " +
		"`workflow/Snakefile` and one script per step in `workflow/scripts/`, every parameter in `workflow/config.yaml` " +
		"with where it comes from, the locked environment in `env/`, the inputs in `data/manifest.tsv`, and the checksum " +
		"of every result in `expected/checksums.tsv`. Every value in `audit.json` is one the pipeline writes, in " +
		"`results/<target>/values.json`; `codeflower-audit verify .` checks them against its copies in `expected/reference/`.\n\n")
	b.WriteString("With [code flower](https://docs.codeflower.app) and Docker, Podman or Apptainer:\n\n```sh\n")
	if len(byHand) > 0 {
		b.WriteString("codeflower reproduce pipeline.tar.gz --data FOLDER --output rerun\n```\n\n")
	} else {
		b.WriteString("codeflower reproduce pipeline.tar.gz --output rerun\n```\n\n")
	}
	image := mapOf(manifest["image"])
	imageName := str(image["ref"])
	if digest := str(image["digest"]); digest != "" {
		imageName += "@" + digest
	} else if id := str(image["id"]); id != "" && imageName == "" {
		imageName = id
	}
	b.WriteString("It downloads the inputs and checks their sha256, restores the environment from the lockfiles")
	if imageName != "" {
		fmt.Fprintf(&b, " in the sandbox image the audit used (`%s`)", imageName)
	}
	b.WriteString(", runs the pipeline without network and compares every result with the audit's.")
	resources := mapOf(manifest["resources"])
	if seconds, ok := resources["wall_seconds"].(float64); ok && seconds > 0 {
		fmt.Fprintf(&b, " The audit's run took %s on %s cores", humanDuration(seconds), str(resources["cores"]))
		if memory, ok := resources["peak_rss_mb"].(float64); ok && memory > 0 {
			fmt.Fprintf(&b, ", with up to %.0f MB of memory", memory)
		}
		b.WriteString(".")
	}
	b.WriteString("\n")

	if len(inputs) > 0 {
		b.WriteString("\n### Inputs\n\n| Input | How to get it | Size | sha256 |\n|---|---|---|---|\n")
		for _, input := range inputs {
			_, packed := os.Stat(filepath.Join(pipeline, filepath.FromSlash(input.path)))
			how := ""
			switch {
			case packed == nil:
				how = "in the archive"
				if input.source != "" {
					how += ": " + input.source
				}
			case input.manual != "":
				how = "**by hand**: " + input.manual
				if input.url != "" {
					how += " (" + input.url + ")"
				}
			default:
				how = "downloaded by `codeflower reproduce` from " + input.url
			}
			short := input.sha256
			if len(short) > 16 {
				short = short[:16] + "…"
			}
			fmt.Fprintf(&b, "| `%s` | %s | %s | `%s` |\n", cell(input.path), cell(how), humanBytes(input.size), short)
		}
		if len(byHand) > 0 {
			b.WriteString("\nThe inputs marked **by hand** cannot be downloaded by a program (a bot check, a sign-in or an " +
				"access agreement), so they are not in the archive: get each one as it says, put them in one folder and " +
				"give it with `--data FOLDER`. Their sha256 (in full in `pipeline/data/manifest.tsv`) makes sure they are " +
				"the files the audit used.\n")
		}
	}

	b.WriteString("\n### Without code flower\n\n")
	environment := mapOf(manifest["environment"])
	var steps []string
	if python := str(environment["python"]); python != "" {
		steps = append(steps, fmt.Sprintf("Python: `uv pip install --require-hashes --no-deps -r %s`", python))
	}
	if r := str(environment["r"]); r != "" {
		steps = append(steps, fmt.Sprintf("R: `renv::restore(lockfile = \"%s\")`", r))
	}
	for _, lock := range list(environment["conda"]) {
		steps = append(steps, fmt.Sprintf("conda: `conda create -p ENV --file %s`", str(lock)))
	}
	b.WriteString("In `pipeline/`, install the environment")
	if len(steps) > 0 {
		b.WriteString(" (" + strings.Join(steps, "; ") + ")")
	}
	b.WriteString(", put every input at its path, and run `snakemake --cores 4`")
	var settings []string
	for name, value := range mapOf(mapOf(manifest["determinism"])["env"]) {
		settings = append(settings, fmt.Sprintf("`%s=%s`", name, str(value)))
	}
	sort.Strings(settings)
	if len(settings) > 0 {
		b.WriteString(" with " + strings.Join(settings, ", ") + " set")
	}
	b.WriteString(".")
	if platform := str(manifest["platform"]); platform != "" {
		fmt.Fprintf(&b, " The audit ran on %s; on another system, numbers can differ in their last digits.", platform)
	}
	b.WriteString("\n")

	var rows []string
	for _, item := range list(card["targets"]) {
		target := mapOf(item)
		compute := mapOf(target["compute"])
		if len(compute) == 0 {
			continue
		}
		level := str(compute["level"])
		if basis := str(compute["basis"]); basis != "" {
			level += " (" + basis + ")"
		}
		from := str(target["starting_point"])
		if limited := str(target["limited_by"]); limited != "" {
			from += ", limited by " + limited
		}
		rows = append(rows, fmt.Sprintf("| %s | %s | %s | %s |", cell(str(target["id"])), cell(str(target["outcome"])),
			cell(from), cell(level)))
	}
	if len(rows) > 0 {
		b.WriteString("\n### What each result needs\n\nWhat reproducing a result from raw data needs, measured or estimated, " +
			"and where the audit started it from:\n\n| Result | Outcome | Audited from | Compute from raw data |\n|---|---|---|---|\n")
		b.WriteString(strings.Join(rows, "\n") + "\n")
	}
	return b.String()
}

// treeHashes is the sha256 of every regular file under root, by its path in it.
func treeHashes(root string) (map[string]string, error) {
	files := map[string]string{}
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || !entry.Type().IsRegular() {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		relative, _ := filepath.Rel(root, path)
		files[filepath.ToSlash(relative)] = SHA256(data)
		return nil
	})
	return files, err
}

// pipelineProblems checks a sealed folder from seal 3 on: pipeline/ is what
// pipeline.tar.gz holds, and the values in audit.json are those the pipeline
// wrote (its reference copies).
func pipelineProblems(folder string, card map[string]any) []string {
	var problems []string
	scratch, err := os.MkdirTemp("", "codeflower-audit-verify-")
	if err != nil {
		return []string{err.Error()}
	}
	defer os.RemoveAll(scratch)
	top, err := tarball.Unpack(filepath.Join(folder, archiveFile), scratch)
	if err != nil {
		return []string{fmt.Sprintf("%s: %v", archiveFile, err)}
	}
	packed, err := treeHashes(top)
	if err != nil {
		return []string{err.Error()}
	}
	unpacked, err := treeHashes(filepath.Join(folder, "pipeline"))
	if err != nil {
		return []string{"pipeline/ is missing"}
	}
	var paths []string
	for path := range packed {
		paths = append(paths, path)
	}
	for path := range unpacked {
		if _, ok := packed[path]; !ok {
			paths = append(paths, path)
		}
	}
	sort.Strings(paths)
	for _, path := range paths {
		switch have, want := unpacked[path], packed[path]; {
		case want == "":
			problems = append(problems, "pipeline/"+path+": not in "+archiveFile)
		case have == "":
			problems = append(problems, "pipeline/"+path+": in "+archiveFile+" but missing")
		case have != want:
			problems = append(problems, "pipeline/"+path+": differs from "+archiveFile)
		}
	}
	results := expectedResults(readOr(filepath.Join(folder, "pipeline", filepath.FromSlash(pipelineExpected))))
	for _, problem := range valuesProblems(list(card["targets"]),
		func(id string) []byte {
			data, err := os.ReadFile(filepath.Join(folder, "pipeline", filepath.FromSlash(referenceValues(id))))
			if err != nil {
				return nil
			}
			return data
		},
		func(id string) bool { return slices.Contains(results, ValuesPath(id)) },
		"pipeline/", "the audit does not say what its pipeline wrote") {
		problems = append(problems, "audit.json: "+strings.TrimPrefix(problem, "targets.yaml: "))
	}
	return problems
}
