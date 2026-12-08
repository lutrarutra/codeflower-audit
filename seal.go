package audit

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/csv"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	tarball "github.com/lutrarutra/codeflower-audit/internal/archive"
)

// AuditFile is the scorecard Score writes in the audit folder and Seal copies.
const AuditFile = "audit.json"

// Files of a sealed folder.
const (
	sealFile       = "SEAL.json"
	reportFile     = "report/index.html"
	reportPDF      = "report/report.pdf"
	archiveFile    = "pipeline.tar.gz"
	transcriptFile = "provenance/transcript.jsonl"
	sessionFile    = "provenance/session.json"
	rootsFile      = "provenance/roots.json"
	tsvFile        = "targets.tsv"
)

// Not sealed: version control and what a registry's checkout adds.
var unsealed = []string{".git"}

var tsvColumns = []string{"id", "kind", "importance", "where", "outcome", "starting_point", "method_source", "gaps",
	"assumptions", "review"}

// SHA256 of some bytes, in hex.
func SHA256(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// ReportPDF is where the report's PDF is expected: beside its HTML, under the
// same name, as `storyteller pdf` writes it.
func ReportPDF(report string) string {
	return strings.TrimSuffix(report, filepath.Ext(report)) + ".pdf"
}

// pdfProblems: the report's PDF exists, is a PDF, and was printed from the
// report as it is now (not before its last change).
func pdfProblems(report string) []string {
	pdf := ReportPDF(report)
	again := "run `storyteller pdf " + report + "` after the report's last finalize"
	info, err := os.Stat(pdf)
	if err != nil {
		return []string{pdf + " is missing: " + again}
	}
	if !isPDF(pdf) {
		return []string{pdf + " is not a PDF: " + again}
	}
	if html, err := os.Stat(report); err == nil && info.ModTime().Before(html.ModTime()) {
		return []string{pdf + " is older than the report: " + again}
	}
	return nil
}

func isPDF(path string) bool {
	file, err := os.Open(path)
	if err != nil {
		return false
	}
	defer file.Close()
	head := make([]byte, 5)
	n, _ := io.ReadFull(file, head)
	return n == 5 && string(head) == "%PDF-"
}

// Mark is the part of audit.json's sha256 the report's scorecard shows, so a
// report drawn from other facts is caught.
func Mark(auditJSON []byte) string { return SHA256(auditJSON)[:12] }

// Score validates the facts and writes audit.json. It returns the scorecard.
func Score(dir string) (map[string]any, []string, error) {
	if err := Record(dir, os.Getenv); err != nil {
		return nil, nil, err
	}
	facts, err := Load(dir)
	if err != nil {
		return nil, nil, err
	}
	problems := Validate(facts, true)
	if len(problems.Errors) > 0 {
		return nil, problems.Errors, errors.New("fix these before scoring (`codeflower-audit check` lists them as you go)")
	}
	card, err := Scorecard(facts)
	if err != nil {
		return nil, nil, err
	}
	data, err := Canonical(card)
	if err != nil {
		return nil, nil, err
	}
	return card, problems.Warnings, os.WriteFile(filepath.Join(dir, AuditFile), data, 0o644)
}

// FinalProblems are what must hold before sealing, beyond the facts: a
// current audit.json, a safe and final report that says what it says, a packed
// pipeline that backs it (see final.go), and the auditor's recorded review of
// these (see review.go).
func FinalProblems(dir string, facts Facts) []string {
	problems := deliverableProblems(dir, facts)
	if _, err := os.Stat(filepath.Join(dir, AuditFile)); err != nil {
		return problems
	}
	return append(problems, ReviewProblems(dir, facts)...)
}

// deliverableProblems: audit.json, the report and the packed pipeline, without the auditor's review of them.
func deliverableProblems(dir string, facts Facts) []string {
	var problems []string
	data, err := os.ReadFile(filepath.Join(dir, AuditFile))
	if err != nil {
		return []string{"audit.json is missing: run `codeflower-audit score`"}
	}
	if card, err := Scorecard(facts); err == nil {
		if current, err := Canonical(card); err == nil && !bytes.Equal(current, data) {
			problems = append(problems, "audit.json is older than paper.yaml, targets.yaml or consistency.yaml: run `codeflower-audit score`")
		}
	}
	report := str(facts.Paper["report"])
	page, err := os.ReadFile(report)
	switch {
	case report == "" || err != nil:
		problems = append(problems, "paper.yaml: report is not set to the storyteller report's HTML file")
	default:
		for _, problem := range append(ReportContentProblems(page, facts, Mark(data)), ReportProblems(page)...) {
			problems = append(problems, report+": "+problem)
		}
		problems = append(problems, pdfProblems(report)...)
	}
	if archive := str(facts.Paper["archive"]); archive == "" {
		problems = append(problems, "paper.yaml: archive is not set to the packed pipeline (codeflower-repro pack)")
	} else if _, err := os.Stat(archive); err != nil {
		problems = append(problems, "paper.yaml: archive "+archive+" is missing")
	} else {
		problems = append(problems, PipelineProblems(archive, facts)...)
	}
	return problems
}

// SealOptions say where the sealed folder goes and where the transcript comes from.
type SealOptions struct {
	Out string
	// Transcript is the audit chat's transcript as JSON lines; nil seals without one.
	Transcript []byte
	// Roots is the plan the agent kept with code flower's Roots, as RootsPlan
	// gives it; nil seals without one.
	Roots []byte
	// Image is the sandbox image (CODEFLOWER_IMAGE_REF, _DIGEST, _ID).
	Image map[string]any
	Now   time.Time
}

// Seal assembles the audit's public folder and stamps it. It returns the folder.
func Seal(dir string, options SealOptions) (string, map[string]any, error) {
	facts, err := Load(dir)
	if err != nil {
		return "", nil, err
	}
	problems := Validate(facts, true).Errors
	problems = append(problems, FinalProblems(dir, facts)...)
	problems = append(problems, PlanProblems(facts, options.Roots)...)
	if len(problems) > 0 {
		return "", nil, &ProblemsError{Problems: problems, Message: "not sealed"}
	}
	raw, err := os.ReadFile(filepath.Join(dir, AuditFile))
	if err != nil {
		return "", nil, err
	}
	var card map[string]any
	if err := json.Unmarshal(raw, &card); err != nil {
		return "", nil, err
	}
	doi := str(mapOf(card["paper"])["doi"])
	folder := filepath.Join(options.Out, "audit-"+slug(doi))
	var replaces any
	if previous, err := os.ReadFile(filepath.Join(folder, sealFile)); err == nil {
		var seal map[string]any
		if json.Unmarshal(previous, &seal) == nil {
			replaces = seal["root"]
		}
	}
	// The new seal is built beside the folder and replaces it only once it
	// verifies, so a failed seal leaves the previous one (and .git) in place.
	final := folder
	folder = final + ".sealing"
	if err := os.RemoveAll(folder); err != nil {
		return "", nil, err
	}
	if err := os.MkdirAll(filepath.Join(folder, "provenance"), 0o755); err != nil {
		return "", nil, err
	}
	write := func(name string, data []byte) error {
		path := filepath.Join(folder, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return err
		}
		return os.WriteFile(path, data, 0o644)
	}
	copyFile := func(name, from string) error {
		data, err := os.ReadFile(from)
		if err != nil {
			return err
		}
		return write(name, data)
	}
	tsv, err := TargetsTSV(card)
	if err != nil {
		return "", nil, err
	}
	session := map[string]any{
		"auditor":       card["auditor"],
		"image":         options.Image,
		"interventions": card["interventions"],
		"reviews":       reviewsNotAgreed(card),
		"independence":  card["independence"],
		"effort":        card["effort"],
		// The auditor's review before sealing: each item of the checklist, and what was reviewed.
		"pre_seal_review": reviewRecord(dir),
	}
	sessionJSON, err := Canonical(session)
	if err != nil {
		return "", nil, err
	}
	archive := str(facts.Paper["archive"])
	steps := []func() error{
		func() error { return write(AuditFile, raw) },
		func() error { return write(tsvFile, tsv) },
		func() error { return copyFile(reportFile, str(facts.Paper["report"])) },
		func() error { return copyFile(reportPDF, ReportPDF(str(facts.Paper["report"]))) },
		func() error { return copyFile(archiveFile, archive) },
		func() error { return unpackPipeline(archive, folder) },
		func() error { return write(sessionFile, sessionJSON) },
		func() error {
			if options.Transcript == nil {
				return nil
			}
			return write(transcriptFile, options.Transcript)
		},
		func() error {
			if options.Roots == nil {
				return nil
			}
			return write(rootsFile, options.Roots)
		},
		func() error {
			return write("README.md", Readme(card, options.Transcript != nil, options.Roots != nil, filepath.Join(folder, "pipeline")))
		},
	}
	for _, step := range steps {
		if err := step(); err != nil {
			return "", nil, err
		}
	}
	files, err := sealedFiles(folder)
	if err != nil {
		return "", nil, err
	}
	archiveData, err := os.ReadFile(filepath.Join(folder, archiveFile))
	if err != nil {
		return "", nil, err
	}
	seal := map[string]any{
		"seal":              SealVersion,
		"doi":               doi,
		"rubric":            card["rubric"],
		"sealed_at":         options.Now.UTC().Format(time.RFC3339),
		"files":             files,
		"root":              rootHash(files),
		"audit_sha256":      SHA256(raw),
		"archive_sha256":    SHA256(archiveData),
		"transcript_sha256": nil,
		"roots_sha256":      nil,
		"image":             options.Image,
		"replaces":          replaces,
		"signature":         nil,
	}
	if options.Transcript != nil {
		seal["transcript_sha256"] = SHA256(options.Transcript)
	}
	if options.Roots != nil {
		seal["roots_sha256"] = SHA256(options.Roots)
	}
	sealJSON, err := Canonical(seal)
	if err != nil {
		return "", nil, err
	}
	if err := write(sealFile, sealJSON); err != nil {
		return "", nil, err
	}
	if problems := Verify(folder); len(problems) > 0 {
		return folder, nil, &ProblemsError{Problems: problems, Message: "the sealed folder does not verify"}
	}
	if err := replaceSealed(final, folder); err != nil {
		return "", nil, err
	}
	folder = final
	log, err := os.OpenFile(filepath.Join(dir, "seals.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err == nil {
		fmt.Fprintf(log, "%s\t%s\t%s\n", seal["sealed_at"], seal["root"], folder)
		log.Close()
	}
	return folder, seal, nil
}

// replaceSealed moves the unsealed entries (the user's .git) of the previous
// seal into the new one, then puts the new one in its place.
func replaceSealed(final, staged string) error {
	for _, name := range unsealed {
		from := filepath.Join(final, name)
		if _, err := os.Lstat(from); err != nil {
			continue
		}
		if err := os.Rename(from, filepath.Join(staged, name)); err != nil {
			return err
		}
	}
	if err := os.RemoveAll(final); err != nil {
		return err
	}
	return os.Rename(staged, final)
}

// ProblemsError carries the list of problems that stopped a command.
type ProblemsError struct {
	Problems []string
	Message  string
}

func (e *ProblemsError) Error() string { return e.Message }

func reviewsNotAgreed(card map[string]any) map[string]any {
	out := map[string]any{}
	for _, item := range list(card["targets"]) {
		target := mapOf(item)
		if review := reviewOf(target); str(review["status"]) != "agreed" {
			out[str(target["id"])] = review
		}
	}
	return out
}

func unpackPipeline(archive, folder string) error {
	scratch, err := os.MkdirTemp(folder, ".unpack-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(scratch)
	top, err := tarball.Unpack(archive, scratch)
	if err != nil {
		return err
	}
	return os.Rename(top, filepath.Join(folder, "pipeline"))
}

func slug(doi string) string {
	value := strings.Trim(regexp.MustCompile(`[^a-z0-9]+`).ReplaceAllString(strings.ToLower(doi), "-"), "-")
	if len(value) > 80 {
		value = value[:80]
	}
	return value
}

func sealedFiles(folder string) (map[string]any, error) {
	files := map[string]any{}
	err := filepath.WalkDir(folder, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		relative, _ := filepath.Rel(folder, path)
		relative = filepath.ToSlash(relative)
		first, _, _ := strings.Cut(relative, "/")
		if entry.IsDir() {
			if slices.Contains(unsealed, first) {
				return filepath.SkipDir
			}
			return nil
		}
		if relative == sealFile || !entry.Type().IsRegular() {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		files[relative] = SHA256(data)
		return nil
	})
	return files, err
}

func rootHash(files map[string]any) string {
	data, _ := Canonical(files)
	return SHA256(data)
}

// TargetsTSV is the flat per-target table of a scorecard.
func TargetsTSV(card map[string]any) ([]byte, error) {
	var buffer bytes.Buffer
	writer := csv.NewWriter(&buffer)
	writer.Comma = '\t'
	if err := writer.Write(tsvColumns); err != nil {
		return nil, err
	}
	join := func(value any) string {
		var parts []string
		for _, item := range list(value) {
			parts = append(parts, str(item))
		}
		return strings.Join(parts, ",")
	}
	for _, item := range list(card["targets"]) {
		t := mapOf(item)
		row := []string{str(t["id"]), str(t["kind"]), str(t["importance"]), str(t["where"]), str(t["outcome"]),
			str(t["starting_point"]), str(t["method_source"]), join(t["gaps"]), join(t["assumptions"]),
			str(reviewOf(t)["status"])}
		if err := writer.Write(row); err != nil {
			return nil, err
		}
	}
	writer.Flush()
	return buffer.Bytes(), writer.Error()
}

// Readme is the sealed folder's README: the scorecard rows as a table, what
// is where, and how to rerun the pipeline folder it seals (see rerun.go).
func Readme(card map[string]any, transcript, roots bool, pipeline string) []byte {
	paper, scores := mapOf(card["paper"]), mapOf(card["scores"])
	var b strings.Builder
	title := str(paper["title"])
	if title == "" {
		title = str(paper["doi"])
	}
	fmt.Fprintf(&b, "# Audit: %s\n\n", title)
	var byline []string
	if authors := list(paper["authors"]); len(authors) > 0 {
		first := str(authors[0])
		if len(authors) > 1 {
			first += " et al."
		}
		byline = append(byline, first)
	}
	if year := str(paper["year"]); year != "" {
		byline = append(byline, year)
	}
	byline = append(byline, fmt.Sprintf("[doi:%s](https://doi.org/%s)", str(paper["doi"]), str(paper["doi"])),
		fmt.Sprintf("audited %s with code flower (rubric %s)", str(card["audited"]), str(card["rubric"])))
	fmt.Fprintf(&b, "%s\n\n", strings.Join(byline, " · "))
	if who := str(scores["auditor"]); who != "" {
		fmt.Fprintf(&b, "Audited by %s.\n\n", who)
	}
	fmt.Fprintf(&b, "**%s**\n\n| Score | Value | What it means |\n|---|---|---|\n", str(scores["headline"]))
	cell := func(value string) string { return strings.ReplaceAll(value, "|", "\\|") }
	for _, item := range list(scores["rows"]) {
		row := mapOf(item)
		value := str(row["display"])
		if str(row["kind"]) == "stacked" {
			var parts []string
			for _, segment := range list(row["segments"]) {
				s := mapOf(segment)
				if count := str(s["count"]); count != "0" {
					parts = append(parts, count+" "+str(s["name"]))
				}
			}
			value = strings.Join(parts, ", ")
		}
		if value == "" {
			value = "n/a"
		}
		fmt.Fprintf(&b, "| %s | %s | %s |\n", cell(str(row["label"])), cell(value), cell(str(row["note"])))
	}
	var badges []string
	for _, item := range list(scores["badges"]) {
		badges = append(badges, str(mapOf(item)["label"]))
	}
	if len(badges) == 0 {
		badges = []string{"none"}
	}
	fmt.Fprintf(&b, "\nBadges: %s\n\n## What is here\n\n", strings.Join(badges, ", "))
	b.WriteString("- `report/index.html`: the audit report; download it and open it in a browser. " +
		"`report/report.pdf`: the same report printed.\n")
	b.WriteString("- `audit.json`: every fact and score with what it means, machine readable " +
		"([schema](https://docs.codeflower.app/schema/audit.json)); `targets.tsv`: one row per result checked.\n")
	b.WriteString("- `pipeline/` and `pipeline.tar.gz`: the Snakemake pipeline the audit ran, without data or image " +
		"(see How to rerun).\n")
	b.WriteString("- `provenance/`: the auditor, versions, interventions, revisions and dissents")
	if roots {
		b.WriteString(", the plan the auditor kept (`roots.json`: each line of work, its todos and conclusion)")
	}
	if transcript {
		b.WriteString(", and the audit chat (redacted)")
	}
	b.WriteString(".\n- `SEAL.json`: the sha256 of every file. Check them, and that the scores follow from the facts, with " +
		"`codeflower-audit verify .`\n")
	b.WriteString(rerunSection(card, pipeline))
	b.WriteString("\nDo not edit these files: an edit breaks the seal. To change the audit, reopen it " +
		"in code flower and seal it again.\n")
	return []byte(b.String())
}

// Verify checks a sealed folder: every hash, and the cross-checks a hand edit
// breaks (scores that do not follow from the facts, a report drawn from
// other facts or running its own code, a revision the transcript never shows).
func Verify(folder string) []string {
	var problems []string
	add := func(format string, args ...any) { problems = append(problems, fmt.Sprintf(format, args...)) }
	sealData, err := os.ReadFile(filepath.Join(folder, sealFile))
	if err != nil {
		return []string{"SEAL.json is missing: this folder was not sealed"}
	}
	var seal map[string]any
	if err := json.Unmarshal(sealData, &seal); err != nil {
		return []string{"SEAL.json is not JSON"}
	}
	version, _ := integer(seal["seal"])
	if version < 1 || version > SealVersion {
		add("SEAL.json: seal version %v is not one this codeflower knows", seal["seal"])
	}
	files, err := sealedFiles(folder)
	if err != nil {
		return append(problems, err.Error())
	}
	listed := mapOf(seal["files"])
	var paths []string
	for path := range listed {
		paths = append(paths, path)
	}
	for path := range files {
		if _, ok := listed[path]; !ok {
			paths = append(paths, path)
		}
	}
	sort.Strings(paths)
	for _, path := range paths {
		have, present := files[path]
		want, sealed := listed[path]
		switch {
		case !present:
			add("%s: sealed but missing", path)
		case !sealed:
			add("%s: added after sealing", path)
		case have != want:
			add("%s: changed after sealing", path)
		}
	}
	if rootHash(listed) != str(seal["root"]) {
		add("SEAL.json: root does not match its file list")
	}
	raw, err := os.ReadFile(filepath.Join(folder, AuditFile))
	if err != nil {
		return append(problems, "audit.json is missing")
	}
	if SHA256(raw) != str(seal["audit_sha256"]) {
		add("audit.json: does not match SEAL.json")
	}
	var card map[string]any
	if err := json.Unmarshal(raw, &card); err != nil {
		return append(problems, "audit.json is not JSON")
	}
	if canonical, err := Canonical(card); err != nil || !bytes.Equal(canonical, raw) {
		add("audit.json: not written by codeflower-audit (its formatting differs)")
	}
	stated := card["scores"]
	delete(card, "scores")
	derived, err := DeriveScores(card)
	if err != nil {
		add("audit.json: cannot derive the scores: %v", err)
	} else {
		a, _ := Canonical(stated)
		b, _ := Canonical(derived)
		if !bytes.Equal(a, b) {
			add("audit.json: the scores do not follow from its facts with rubric %s", str(card["rubric"]))
		}
	}
	card["scores"] = stated
	if tsv, err := TargetsTSV(card); err != nil || !bytes.Equal(tsv, readOr(filepath.Join(folder, tsvFile))) {
		add("targets.tsv: does not match audit.json")
	}
	page, err := os.ReadFile(filepath.Join(folder, reportFile))
	if err != nil {
		add("report/index.html is missing")
	} else {
		if !bytes.Contains(page, []byte(Mark(raw))) {
			add("report/index.html: its scorecard is not drawn from this audit.json")
		}
		for _, problem := range ReportProblems(page) {
			add("report/index.html: %s", problem)
		}
	}
	// Seal 3: pipeline/ is the archive unpacked, and the values in audit.json are those it wrote.
	if version >= 3 {
		problems = append(problems, pipelineProblems(folder, card)...)
	}
	// Seal 2 carries the report printed; seal 1 folders have only the HTML.
	if version >= 2 {
		if _, err := os.Stat(filepath.Join(folder, reportPDF)); err != nil {
			add("%s is missing", reportPDF)
		} else if !isPDF(filepath.Join(folder, reportPDF)) {
			add("%s is not a PDF", reportPDF)
		}
	}
	if want := str(seal["transcript_sha256"]); want != "" {
		transcript, err := os.ReadFile(filepath.Join(folder, transcriptFile))
		if err != nil {
			add("provenance/transcript.jsonl is missing")
		} else {
			if SHA256(transcript) != want {
				add("provenance/transcript.jsonl: does not match SEAL.json")
			}
			said := strings.ToLower(string(transcript))
			for _, item := range list(card["targets"]) {
				target := mapOf(item)
				status := str(reviewOf(target)["status"])
				if (status == "revised" || status == "dissent") && !strings.Contains(said, strings.ToLower(str(target["id"]))) {
					add("%s: %s in audit.json, but the transcript never mentions it", str(target["id"]), status)
				}
			}
		}
	}
	if want := str(seal["roots_sha256"]); want != "" {
		plan, err := os.ReadFile(filepath.Join(folder, rootsFile))
		if err != nil {
			add("provenance/roots.json is missing")
		} else if SHA256(plan) != want {
			add("provenance/roots.json: does not match SEAL.json")
		} else if _, err := RootsPlan(plan); err != nil {
			add("provenance/roots.json: %v", err)
		}
	}
	if want := str(seal["archive_sha256"]); want != "" && SHA256(readOr(filepath.Join(folder, archiveFile))) != want {
		add("pipeline.tar.gz: does not match SEAL.json")
	}
	return problems
}

func readOr(path string) []byte {
	data, _ := os.ReadFile(path)
	return data
}

// Transcript asks the code flower worker (the bridge's show socket) for the
// audit chat's transcript, redacted, as JSON lines.
func Transcript(socketPath, agent, sessionID string) ([]byte, error) {
	if socketPath == "" {
		return nil, errors.New("no code flower worker to ask for the chat's transcript (CODEFLOWER_SHOW_SOCKET is not set): seal in the sandbox, or pass --no-transcript")
	}
	connection, err := net.DialTimeout("unix", socketPath, 10*time.Second)
	if err != nil {
		return nil, fmt.Errorf("could not reach the code flower worker: %w", err)
	}
	defer connection.Close()
	_ = connection.SetDeadline(time.Now().Add(60 * time.Second))
	request := map[string]any{"op": "audit-transcript", "agent": nilIfEmpty(agent), "sessionId": nilIfEmpty(sessionID)}
	data, _ := json.Marshal(request)
	if _, err := connection.Write(append(data, '\n')); err != nil {
		return nil, err
	}
	reply, err := io.ReadAll(bufio.NewReader(connection))
	if err != nil {
		return nil, err
	}
	var answer struct {
		Error   string            `json:"error"`
		Records []json.RawMessage `json:"records"`
	}
	if err := json.Unmarshal(reply, &answer); err != nil {
		return nil, errors.New("the code flower worker sent no transcript")
	}
	if answer.Error != "" {
		return nil, fmt.Errorf("transcript: %s", answer.Error)
	}
	var out bytes.Buffer
	for _, record := range answer.Records {
		var value any
		if err := json.Unmarshal(record, &value); err != nil {
			return nil, err
		}
		line, _ := json.Marshal(value) // map keys sorted, one line
		out.Write(line)
		out.WriteByte('\n')
	}
	return out.Bytes(), nil
}

func nilIfEmpty(value string) any {
	if value == "" {
		return nil
	}
	return value
}

// AuditorLine says who audited on what: "Claude Code (Opus 5.5) on 2 CPUs, 8 GiB memory, no GPU, batch jobs: slurm".
func AuditorLine(auditor map[string]any) string {
	who := str(auditor["agent"])
	if model := str(auditor["model"]); model != "" {
		if who == "" {
			who = model
		} else {
			who += " (" + model + ")"
		}
	}
	resources := mapOf(auditor["resources"])
	if len(resources) == 0 {
		return who
	}
	var parts []string
	if cpus := str(resources["cpus"]); cpus != "" {
		parts = append(parts, cpus+" CPUs")
	}
	if memory := str(resources["memory_gib"]); memory != "" {
		parts = append(parts, memory+" GiB memory")
	}
	if gpus := list(resources["gpus"]); len(gpus) > 0 {
		var names []string
		for _, gpu := range gpus {
			names = append(names, str(gpu))
		}
		parts = append(parts, "GPU: "+strings.Join(names, "; "))
	} else {
		parts = append(parts, "no GPU")
	}
	if jobs := str(resources["batch_jobs"]); jobs != "" {
		parts = append(parts, "batch jobs: "+jobs)
	}
	line := strings.Join(parts, ", ")
	if who == "" {
		return "on " + line
	}
	return who + " on " + line
}

// RootsPlan is the plan for the seal from what `codeflower-roots tree --json`
// prints: the ideas, each with its id, title, status, what it builds on and
// needs, todos, files, conclusion and comments, as canonical JSON. The chats
// that worked on an idea are left out: their session ids mean nothing to a
// reader. It is nil for a map with no ideas, and fails on anything that is
// not a map of ideas.
func RootsPlan(raw []byte) ([]byte, error) {
	var tree struct {
		Ideas []map[string]any `json:"ideas"`
	}
	if err := json.Unmarshal(raw, &tree); err != nil {
		return nil, fmt.Errorf("not a map of ideas: %w", err)
	}
	if tree.Ideas == nil {
		return nil, errors.New("not a map of ideas: no ideas")
	}
	if len(tree.Ideas) == 0 {
		return nil, nil
	}
	keep := []string{"id", "title", "status", "from", "needs", "todos", "files", "conclusion", "comments", "created", "updated"}
	ideas := make([]any, 0, len(tree.Ideas))
	for _, idea := range tree.Ideas {
		if _, ok := idea["id"].(float64); !ok {
			return nil, errors.New("not a map of ideas: an idea has no id")
		}
		if title, _ := idea["title"].(string); strings.TrimSpace(title) == "" {
			return nil, fmt.Errorf("not a map of ideas: idea %v has no title", idea["id"])
		}
		out := map[string]any{}
		for _, key := range keep {
			if value, ok := idea[key]; ok {
				out[key] = value
			}
		}
		ideas = append(ideas, out)
	}
	return Canonical(map[string]any{"ideas": ideas})
}
