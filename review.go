package audit

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// ReviewFile records the auditor's review before sealing, in the audit folder:
// a status for every item of the checklist, and which audit.json, report and
// pipeline archive were reviewed. `codeflower-audit review` writes it; check
// --final and seal refuse an audit without it, so the review cannot be
// forgotten. What it cannot show is how carefully each item was checked.
const ReviewFile = "pre-seal.yaml"

// ReviewStatuses are what an item of the checklist can be: checked and fine,
// checked and fixed (the note says what), or not applicable (the note says why).
var ReviewStatuses = []string{"ok", "fixed", "n/a"}

// ReviewItem is one thing the auditor checks before sealing.
type ReviewItem struct {
	ID   string
	Text string
}

// ReviewGroup is a part of the checklist.
type ReviewGroup struct {
	Title string
	Items []ReviewItem
}

// ReviewChecklist is the checklist of the skill's references/pre-seal.md, which
// says how to check each item: what a program cannot decide (final.go has the
// rest). A test keeps the two lists the same.
var ReviewChecklist = []ReviewGroup{
	{"The facts against the evidence", []ReviewItem{
		{"values-current", "Each target's evidence.values are the numbers in its result file now, after the last pipeline run."},
		{"reported-as-printed", "Each reported value is what the paper prints, at its precision, in the place `where` names."},
		{"outcomes-follow-rubric", "Each outcome is the one the rubric gives for these values and this tolerance."},
		{"targets-complete", "The targets are still what the paper's conclusions rest on; what was left out is skipped or blocked, with why."},
		{"key-is-abstract", "`key` marks what backs the abstract, not what reproduced well."},
		{"facts-as-happened", "Availability, each artefact's access and licence, and each target's starting_point, method_source, compute and limited_by say what happened."},
	}},
	{"The findings", []ReviewItem{
		{"finding-paper-faithful", "Each finding.paper is what the paper says, not a version that is easier to contradict."},
		{"finding-audit-numbers", "Each finding.audit states what was found, with the numbers that show it."},
		{"finding-why-supported", "Each finding.why rests on something a reader can check, or says that the cause could not be told."},
		{"finding-cause", "Each cause is the most likely one; not-reproduced only when nothing else explains the difference."},
	}},
	{"The report against the facts", []ReviewItem{
		{"summary-matches", "The summary says what the scorecard and the findings say: the same counts and key results, no softer, no harder."},
		{"numbers-match", "Every number typed into the report equals the value in targets.yaml or in the result file."},
		{"sections-show-comparison", "Each section of a result that differs shows the paper's values, the audit's, and the evidence for why."},
		{"scope-sections-match", "Scope and resources, Not attempted, Assumptions, Gaps and openness, and Effort match paper.yaml and targets.yaml."},
		{"no-overclaim", "Nothing in the report claims more than was done (depth, starting point, what was rerun)."},
		{"rerun-command", "How to rerun gives the command that works on the packed archive."},
	}},
	{"The pipeline", []ReviewItem{
		{"config-sources-real", "Each comment in config.yaml names a real source: a section of the paper, the authors' file and line, or a declared assumption."},
		{"no-paper-inputs", "No result of the paper is an input, and nothing was tuned towards the paper after comparing (integrity rules 2 and 3)."},
		{"archive-tested", "codeflower-repro test passed on the archive that paper.yaml names, after the last change."},
		{"archive-contents", "The archive holds no data or code whose licence forbids redistribution, and nothing from audit/source/."},
	}},
	{"Fairness, licences and what becomes public", []ReviewItem{
		{"fair-wording", "Findings and sections describe what differs and what was missing, never intent."},
		{"paper-figures-licence", "The report holds none of the paper's own figures or tables, unless the paper is CC-BY or CC0 and they are credited."},
		{"plan-agrees", "The plan in Roots is redrawn in the report, and its conclusions agree with the outcomes."},
		{"user-knows-public", "The user knows that the folder, this chat's transcript and the plan with their comments will be public."},
	}},
}

// reviewAnswer is the auditor's answer to one item.
type reviewAnswer struct {
	Status string
	Note   string
}

// review is ReviewFile as read: the answers by item id, and what was reviewed (nil before the first record).
type review struct {
	answers  map[string]reviewAnswer
	reviewed map[string]any
}

func loadReview(dir string) (*review, error) {
	path := filepath.Join(dir, ReviewFile)
	value, err := readYAML(path, false)
	if err != nil || value == nil {
		return nil, err
	}
	mapping, ok := value.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("%s is not a mapping", path)
	}
	out := &review{answers: map[string]reviewAnswer{}}
	if stamp, ok := mapping["reviewed"].(map[string]any); ok {
		out.reviewed = stamp
	}
	for id, item := range mapOf(mapping["items"]) {
		// `values-current: ok` is short for {status: ok}.
		answer := reviewAnswer{Status: str(item)}
		if fields, ok := item.(map[string]any); ok {
			answer = reviewAnswer{Status: str(fields["status"]), Note: strings.TrimSpace(str(fields["note"]))}
		}
		out.answers[id] = answer
	}
	return out, nil
}

// answerProblems are the items without a usable answer.
func (r *review) answerProblems() []string {
	var problems, open []string
	known := map[string]bool{}
	for _, group := range ReviewChecklist {
		for _, item := range group.Items {
			known[item.ID] = true
			answer := r.answers[item.ID]
			switch {
			case answer.Status == "":
				open = append(open, item.ID)
			case !slices.Contains(ReviewStatuses, answer.Status):
				problems = append(problems, fmt.Sprintf("%s: status must be one of %s", item.ID, strings.Join(ReviewStatuses, ", ")))
			case answer.Status != "ok" && answer.Note == "":
				problems = append(problems, fmt.Sprintf("%s: %s needs a note: %s", item.ID, answer.Status,
					map[string]string{"fixed": "what you fixed", "n/a": "why it does not apply"}[answer.Status]))
			}
		}
	}
	if len(open) > 0 {
		problems = append(problems, fmt.Sprintf("%d of %d items have no status yet: %s", len(open), len(known), strings.Join(open, ", ")))
	}
	var unknown []string
	for id := range r.answers {
		if !known[id] {
			unknown = append(unknown, id)
		}
	}
	slices.Sort(unknown)
	for _, id := range unknown {
		problems = append(problems, fmt.Sprintf("%s is not an item of the checklist", id))
	}
	return problems
}

// render writes ReviewFile: the checklist in its fixed order, each item with
// what it asks, so the file reads without the skill next to it.
func (r *review) render() []byte {
	var b strings.Builder
	b.WriteString("# The review before sealing. The codeflower-audit skill's references/pre-seal.md says how to check\n" +
		"# each item. Give every item a status:\n" +
		"#   ok     checked, and it holds\n" +
		"#   fixed  it did not hold and you fixed it: say what in note\n" +
		"#   n/a    it does not apply to this audit: say why in note\n" +
		"# Then run `codeflower-audit review` again: it records which audit.json, report and pipeline archive you\n" +
		"# reviewed. seal refuses an audit that was not reviewed, or that changed since. This file is sealed with\n" +
		"# the audit (provenance/session.json).\n")
	if r.reviewed == nil {
		b.WriteString("reviewed: null  # codeflower-audit review fills this in\n")
	} else {
		b.WriteString("reviewed:  # by codeflower-audit review: do not edit\n")
		for _, key := range []string{"at", "audit", "report", "archive"} {
			fmt.Fprintf(&b, "  %s: %s\n", key, quoted(str(r.reviewed[key])))
		}
	}
	b.WriteString("items:\n")
	for _, group := range ReviewChecklist {
		fmt.Fprintf(&b, "\n  # %s\n", group.Title)
		for _, item := range group.Items {
			answer := r.answers[item.ID]
			status := answer.Status
			if status != "" {
				status = " " + status
			}
			fmt.Fprintf(&b, "  %s:\n    # %s\n    status:%s\n    note: %s\n", item.ID, item.Text, status, quoted(answer.Note))
		}
	}
	return []byte(b.String())
}

// quoted is a string as a YAML scalar on one line (a JSON string is one).
func quoted(text string) string {
	data, _ := json.Marshal(text)
	return string(data)
}

// reviewedNow is what a review covers: the sha256 of audit.json, the report and the pipeline archive.
func reviewedNow(dir string, facts Facts) (map[string]any, error) {
	out := map[string]any{}
	for key, path := range map[string]string{
		"audit": filepath.Join(dir, AuditFile), "report": str(facts.Paper["report"]), "archive": str(facts.Paper["archive"]),
	} {
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		out[key] = SHA256(data)
	}
	return out, nil
}

// ReviewProblems are what stops a seal for want of the review before it: no
// ReviewFile, items without an answer, or an audit.json, report or archive
// that changed after the review was recorded.
func ReviewProblems(dir string, facts Facts) []string {
	path := filepath.Join(dir, ReviewFile)
	recorded, err := loadReview(dir)
	if err != nil {
		return []string{err.Error()}
	}
	if recorded == nil {
		return []string{path + " is missing: the audit was not reviewed before sealing. Run `codeflower-audit review` and go " +
			"through its checklist (the skill's references/pre-seal.md)"}
	}
	var problems []string
	for _, problem := range recorded.answerProblems() {
		problems = append(problems, path+": "+problem)
	}
	if len(problems) > 0 {
		return problems
	}
	if recorded.reviewed == nil {
		return []string{path + ": every item has a status, but the review is not recorded: run `codeflower-audit review`"}
	}
	now, err := reviewedNow(dir, facts)
	if err != nil {
		return nil // a missing report or archive is reported with the deliverables
	}
	var changed []string
	for _, part := range [][2]string{{"audit", "audit.json"}, {"report", "the report"}, {"archive", "the pipeline archive"}} {
		if str(recorded.reviewed[part[0]]) != now[part[0]] {
			changed = append(changed, part[1])
		}
	}
	if len(changed) > 0 {
		return []string{fmt.Sprintf("%s: %s changed since the review: check again the items the change touches, update their "+
			"status, and run `codeflower-audit review` to record it", path, strings.Join(changed, " and "))}
	}
	return nil
}

// ReviewResult is what Review did.
type ReviewResult struct {
	Path string
	// Started: the checklist was written, with no answers yet.
	Started bool
	// Recorded: every item has an answer, and what was reviewed is recorded.
	Recorded bool
	// Problems: items without a usable answer, or what must be fixed before the review counts.
	Problems []string
	Items    int
}

// Review starts or records the review before sealing. Without ReviewFile it
// writes the checklist for the auditor to fill in. With every item answered,
// and the audit otherwise ready to seal, it records which audit.json, report
// and archive were reviewed. It rewrites the file in its fixed form each time,
// keeping the answers.
func Review(dir string, now time.Time) (ReviewResult, error) {
	result := ReviewResult{Path: filepath.Join(dir, ReviewFile)}
	for _, group := range ReviewChecklist {
		result.Items += len(group.Items)
	}
	facts, err := Load(dir)
	if err != nil {
		return result, err
	}
	recorded, err := loadReview(dir)
	if err != nil {
		return result, err
	}
	if recorded == nil {
		result.Started = true
		return result, os.WriteFile(result.Path, (&review{}).render(), 0o644)
	}
	recorded.reviewed = nil
	result.Problems = recorded.answerProblems()
	if len(result.Problems) == 0 {
		// The review is of the finished audit: nothing else may stand between it and the seal.
		result.Problems = append(Validate(facts, true).Errors, deliverableProblems(dir, facts)...)
	}
	if len(result.Problems) == 0 {
		stamp, err := reviewedNow(dir, facts)
		if err != nil {
			return result, err
		}
		stamp["at"] = now.UTC().Format(time.RFC3339)
		recorded.reviewed = stamp
		result.Recorded = true
	}
	return result, os.WriteFile(result.Path, recorded.render(), 0o644)
}

// reviewRecord is the review as the sealed folder keeps it (provenance/session.json).
func reviewRecord(dir string) any {
	recorded, err := loadReview(dir)
	if err != nil || recorded == nil {
		return nil
	}
	items := map[string]any{}
	for id, answer := range recorded.answers {
		item := map[string]any{"status": answer.Status}
		if answer.Note != "" {
			item["note"] = answer.Note
		}
		items[id] = item
	}
	return map[string]any{"reviewed": recorded.reviewed, "items": items}
}
