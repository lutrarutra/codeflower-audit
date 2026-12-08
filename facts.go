// Package audit checks, scores, seals and verifies paper audits: the
// deliverables the codeflower-audit skill (in the sandbox image) has an agent
// produce. Everything that decides a score or stamps a result is here, not in
// the agent's hands: `codeflower-audit` runs it in the sandbox, on the user's
// computer and in the registry, so all three apply the same rubric and checks.
//
// An audit's facts are in audit/ in the workspace (paper.yaml, targets.yaml,
// consistency.yaml); Score writes audit.json (the facts and the scores the
// rubric derives from them), Seal assembles the public folder and stamps it
// (SEAL.json), and Verify recomputes the stamp and every cross-check.
package audit

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"
)

// Versions of what this package writes and reads.
const (
	AuditVersion = 1
	Rubric       = 1
	// SealVersion 2 adds report/report.pdf; 3 makes pipeline/ the archive unpacked and every value in
	// audit.json one the pipeline wrote (results/<id>/values.json), and adds "How to rerun" to the
	// README. Verify still accepts 1 and 2.
	SealVersion = 3
)

// Vocabularies of the rubric (the skill's references/rubric.md explains them).
var (
	Outcomes       = []string{"exact", "close", "consistent", "inconsistent", "failed", "blocked", "skipped"}
	Reproduced     = []string{"exact", "close"}
	NotAttempted   = []string{"blocked", "skipped"}
	TargetKinds    = []string{"figure", "table", "number", "claim"}
	Importance     = []string{"key", "supporting"}
	StartingPoints = []string{"raw", "processed", "author-intermediate", "reported-values"}
	MethodSources  = []string{"paper", "author-code", "assumed"}
	Gaps           = []string{
		"data-unavailable", "data-controlled-access", "data-broken-link", "data-license-restrictive",
		"code-missing", "code-broken", "code-no-license", "code-restrictive-license", "proprietary-software-required",
		"parameter-unspecified", "version-unspecified", "randomness-unseeded",
		"compute-too-large", "results-differ", "other",
	}
	// From least to most open: the order of the scorecard's steps.
	CodeAccess    = []string{"not-found", "proprietary", "on-request", "source-available", "open-source"}
	DataAccess    = []string{"not-found", "on-request", "controlled", "registration", "open"}
	ArtefactKinds = []string{"code", "data", "software"}
	Availability  = []string{"data", "code", "environment", "methods"}
	Impacts       = []string{"none", "minor", "major", "unknown"}
	Interventions = []string{"download", "access", "fix", "revision", "dissent", "other"}
	Reviews       = []string{"agreed", "revised", "dissent"}
	Resolutions   = []string{"explained", "unexplained"}
	// Why a result differs from the paper, most likely (a target's finding.cause).
	Causes = []string{"method-unspecified", "software-versions", "randomness", "data-differs", "data-missing",
		"paper-inconsistent", "not-reproduced", "unknown"}
	// Outcomes whose target says what differs from the paper and why (finding).
	NeedFinding = []string{"consistent", "inconsistent", "failed"}
	EaseBands   = []string{"easy", "moderate", "hard", "very hard"}
	// How deep an audit goes, shallow to deep: from the authors' results, from processed data, from raw data.
	Depths = []string{"results", "processed", "full"}
	// Why a target was audited below full depth, or skipped.
	LimitedBy = []string{"resources", "time", "data-access", "choice", "paper"}
	// What reproducing a result from raw data needs, from least to most.
	ComputeLevels = []string{"laptop", "workstation", "gpu", "cluster", "supercomputer"}
	ComputeBasis  = []string{"measured", "estimated"}
	// Ease points at or below each threshold give that band; more is "very hard".
	EaseThresholds = []int{2, 6, 12}
)

const defaultRelativeTolerance = 0.01

var (
	targetID   = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,63}$`)
	doiPattern = regexp.MustCompile(`^10\.\d{4,9}/\S+$`)
)

// TargetFields are the fields of a target that audit.json keeps, in this order of importance.
var TargetFields = []string{"id", "kind", "where", "statement", "importance", "reported", "tolerance",
	"tolerance_reason", "starting_point", "method_source", "assumptions", "outcome", "finding", "gaps", "limited_by", "compute",
	"evidence", "review", "note"}

// depthOf is the depth a starting point means.
var depthOf = map[string]string{"raw": "full", "processed": "processed", "author-intermediate": "results", "reported-values": "results"}

// RecordedFile is what `codeflower-audit score` records itself, not the agent: the agent and model of
// the chat (from the bridge's session info) and the sandbox's resources (codeflower-doctor --json).
const RecordedFile = "recorded.json"

// Facts are an audit's inputs, as read from its YAML files: plain maps and
// lists, so audit.json keeps whatever the auditor recorded.
type Facts struct {
	Paper       map[string]any
	Targets     []any
	Consistency map[string]any
	// Recorded is recorded.json: what score recorded itself (agent, model, resources).
	Recorded map[string]any
	// valueProblems are values files that could not be read into evidence.values,
	// or that differ from values written by hand (see fillValues).
	valueProblems []string
}

// Load reads paper.yaml, targets.yaml and consistency.yaml from an audit folder.
func Load(dir string) (Facts, error) {
	var facts Facts
	paper, err := readYAML(filepath.Join(dir, "paper.yaml"), true)
	if err != nil {
		return facts, err
	}
	mapping, ok := paper.(map[string]any)
	if !ok {
		return facts, fmt.Errorf("%s is not a mapping", filepath.Join(dir, "paper.yaml"))
	}
	facts.Paper = mapping
	targets, err := readYAML(filepath.Join(dir, "targets.yaml"), false)
	if err != nil {
		return facts, err
	}
	if targets != nil {
		list, ok := targets.([]any)
		if !ok {
			return facts, fmt.Errorf("%s is not a list of targets", filepath.Join(dir, "targets.yaml"))
		}
		facts.Targets = list
	}
	consistency, err := readYAML(filepath.Join(dir, "consistency.yaml"), false)
	if err != nil {
		return facts, err
	}
	facts.Consistency, _ = consistency.(map[string]any)
	if facts.Consistency == nil {
		facts.Consistency = map[string]any{}
	}
	if data, err := os.ReadFile(filepath.Join(dir, RecordedFile)); err == nil {
		var recorded any
		if err := json.Unmarshal(data, &recorded); err != nil {
			return facts, fmt.Errorf("%s: %w", filepath.Join(dir, RecordedFile), err)
		}
		facts.Recorded, _ = recorded.(map[string]any)
	}
	fillValues(&facts)
	return facts, nil
}

func readYAML(path string, required bool) (any, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) && !required {
		return nil, nil
	}
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("%s is missing: start the audit with `codeflower-audit init DOI`", path)
		}
		return nil, err
	}
	var value any
	if err := yaml.Unmarshal(data, &value); err != nil {
		return nil, fmt.Errorf("%s is not valid YAML: %w", path, err)
	}
	return normalize(value), nil
}

// normalize makes YAML values JSON values: string keys, dates as YYYY-MM-DD, whole floats kept.
func normalize(value any) any {
	switch v := value.(type) {
	case map[string]any:
		for key, item := range v {
			v[key] = normalize(item)
		}
		return v
	case map[any]any:
		out := map[string]any{}
		for key, item := range v {
			out[fmt.Sprint(key)] = normalize(item)
		}
		return out
	case []any:
		for i, item := range v {
			v[i] = normalize(item)
		}
		return v
	case time.Time:
		if v.Hour() == 0 && v.Minute() == 0 && v.Second() == 0 {
			return v.Format("2006-01-02")
		}
		return v.UTC().Format(time.RFC3339)
	case int:
		return float64(v)
	case int64:
		return float64(v)
	case uint64:
		return float64(v)
	default:
		return v
	}
}

// Problems are what Validate found: errors block scoring and sealing.
type Problems struct {
	Errors   []string
	Warnings []string
}

func (p *Problems) add(final bool, format string, args ...any) {
	if final {
		p.Errors = append(p.Errors, fmt.Sprintf(format, args...))
	} else {
		p.Warnings = append(p.Warnings, fmt.Sprintf(format, args...))
	}
}

func (p *Problems) err(format string, args ...any)  { p.add(true, format, args...) }
func (p *Problems) warn(format string, args ...any) { p.add(false, format, args...) }

// Validate checks the facts against the rubric's vocabularies and rules.
// final: everything must be decided (score and seal).
func Validate(facts Facts, final bool) Problems {
	var p Problems
	paper := facts.Paper
	if doi := str(paper["doi"]); !doiPattern.MatchString(doi) {
		p.err("paper.yaml: doi is missing or not a DOI")
	}
	availability := mapOf(paper["availability"])
	for _, scale := range Availability {
		value, set := availability[scale]
		if !set || value == nil {
			p.add(final, "paper.yaml: availability.%s is not set (0-3)", scale)
		} else if level, ok := integer(value); !ok || level < 0 || level > 3 {
			p.err("paper.yaml: availability.%s must be 0, 1, 2 or 3", scale)
		}
	}
	depth := mapOf(paper["depth"])
	switch level := str(depth["level"]); {
	case level == "":
		p.add(final, "paper.yaml: depth.level is not set (full, processed or results: agree on it at checkpoint 1)")
	case !slices.Contains(Depths, level):
		p.err("paper.yaml: depth.level must be one of %s", strings.Join(Depths, ", "))
	case level != "full" && str(depth["reason"]) == "":
		p.err("paper.yaml: depth.reason: say why the audit does not go from raw data (resources, time, data access)")
	}
	ids := map[string]bool{}
	for _, item := range facts.Targets {
		if target, ok := item.(map[string]any); ok {
			ids[str(target["id"])] = true
		}
	}
	for i, item := range list(paper["artefacts"]) {
		where := fmt.Sprintf("paper.yaml: artefacts[%d]", i)
		artefact, ok := item.(map[string]any)
		if !ok {
			p.err("%s is not a mapping", where)
			continue
		}
		name := str(artefact["name"])
		kind := str(artefact["kind"])
		if !slices.Contains(ArtefactKinds, kind) {
			p.err("%s: kind must be one of %s", where, strings.Join(ArtefactKinds, ", "))
			continue
		}
		levels := CodeAccess
		if kind == "data" {
			levels = DataAccess
		}
		if !slices.Contains(levels, str(artefact["access"])) {
			p.err("%s (%s): access must be one of %s", where, name, strings.Join(levels, ", "))
		}
		if str(artefact["license"]) == "" {
			p.err("%s (%s): license is missing (an SPDX id, none or custom)", where, name)
		}
		if str(artefact["evidence"]) == "" {
			p.warn("%s (%s): say where the access and licence come from (evidence)", where, name)
		}
		for _, id := range list(artefact["needed_by"]) {
			if !ids[str(id)] {
				p.err("%s: needed_by names unknown target %q", where, str(id))
			}
		}
	}
	if final && len(list(paper["artefacts"])) == 0 {
		p.warn("paper.yaml: no artefacts listed: list the paper's code, data and required software")
	}
	assumptions := map[string]bool{}
	for i, item := range list(paper["assumptions"]) {
		where := fmt.Sprintf("paper.yaml: assumptions[%d]", i)
		assumption, ok := item.(map[string]any)
		if !ok || str(assumption["id"]) == "" {
			p.err("%s needs an id", where)
			continue
		}
		assumptions[str(assumption["id"])] = true
		if !slices.Contains(Impacts, str(assumption["impact"])) {
			p.err("%s: impact must be one of %s", where, strings.Join(Impacts, ", "))
		}
		if assumption["what"] == nil || assumption["why"] == nil {
			p.err("%s: say what was assumed and why", where)
		}
		// An impact is what a rerun with the alternatives showed; without one it is unknown.
		if impact := str(assumption["impact"]); impact != "unknown" && slices.Contains(Impacts, impact) &&
			len(list(assumption["alternatives_tried"])) == 0 {
			p.add(final, "%s (%s): impact %s comes from a rerun with alternatives: list them in alternatives_tried, or set impact unknown",
				where, str(assumption["id"]), impact)
		}
	}
	for i, item := range list(paper["interventions"]) {
		if !slices.Contains(Interventions, str(mapOf(item)["kind"])) {
			p.err("paper.yaml: interventions[%d]: kind must be one of %s", i, strings.Join(Interventions, ", "))
		}
	}
	if final && len(facts.Targets) == 0 {
		p.err("targets.yaml: no targets")
	}
	for _, problem := range facts.valueProblems {
		p.err("%s", problem)
	}
	blind := mapOf(mapOf(paper["independence"])["blind_outcomes"])
	seen := map[string]bool{}
	relied := map[string]bool{}  // assumptions a target relies on
	audited := map[string]bool{} // depths the attempted targets start from
	attempted := 0
	reviewed := map[string]int{} // revised and dissent reviews
	for i, item := range facts.Targets {
		target, ok := item.(map[string]any)
		if !ok {
			p.err("targets.yaml[%d] is not a mapping", i)
			continue
		}
		id := str(target["id"])
		where := "targets.yaml: " + id
		if id == "" {
			where = fmt.Sprintf("targets.yaml: [%d]", i)
		}
		if !targetID.MatchString(id) {
			p.err("%s: id must be lowercase letters, digits and dashes (fig2b, table1, claim-3)", where)
		} else if seen[id] {
			p.err("%s: duplicate id", where)
		}
		seen[id] = true
		if !slices.Contains(TargetKinds, str(target["kind"])) {
			p.err("%s: kind must be one of %s", where, strings.Join(TargetKinds, ", "))
		}
		if !slices.Contains(Importance, str(target["importance"])) {
			p.err("%s: importance must be one of %s", where, strings.Join(Importance, ", "))
		}
		if str(target["statement"]) == "" || str(target["where"]) == "" {
			p.err("%s: say where it is in the paper (where) and what it shows (statement)", where)
		}
		outcome := str(target["outcome"])
		if outcome == "" {
			p.add(final, "%s: no outcome yet", where)
			continue
		}
		if !slices.Contains(Outcomes, outcome) {
			p.err("%s: outcome must be one of %s", where, strings.Join(Outcomes, ", "))
			continue
		}
		for _, gap := range list(target["gaps"]) {
			if !slices.Contains(Gaps, str(gap)) {
				p.err("%s: unknown gap %q (one of %s)", where, str(gap), strings.Join(Gaps, ", "))
			}
		}
		for _, assumption := range list(target["assumptions"]) {
			if !assumptions[str(assumption)] {
				p.err("%s: unknown assumption %q", where, str(assumption))
			}
			relied[str(assumption)] = true
		}
		if (outcome == "blocked" || outcome == "failed" || outcome == "inconsistent") && len(list(target["gaps"])) == 0 {
			p.err("%s: a %s target names its gaps", where, outcome)
		}
		checkFinding(&p, final, where, outcome, target["finding"])
		if !slices.Contains(NotAttempted, outcome) {
			if !slices.Contains(StartingPoints, str(target["starting_point"])) {
				p.err("%s: starting_point must be one of %s", where, strings.Join(StartingPoints, ", "))
			}
			if !slices.Contains(MethodSources, str(target["method_source"])) {
				p.err("%s: method_source must be one of %s", where, strings.Join(MethodSources, ", "))
			}
			if str(target["method_source"]) == "assumed" && len(list(target["assumptions"])) == 0 {
				p.err("%s: method_source assumed needs the assumptions it relies on", where)
			}
			evidence := mapOf(target["evidence"])
			if outcome != "failed" && str(evidence["path"]) == "" && len(mapOf(evidence["values"])) == 0 {
				p.err("%s: evidence needs the result's path or its values", where)
			}
			if !defaultTolerance(target["tolerance"]) && str(target["tolerance_reason"]) == "" {
				p.err("%s: a tolerance looser than the default needs tolerance_reason", where)
			}
			attempted++
			audited[depthOf[str(target["starting_point"])]] = true
			checkValues(&p, where, outcome, target)
		}
		belowFull := outcome == "skipped" ||
			(!slices.Contains(NotAttempted, outcome) && depthOf[str(target["starting_point"])] != "" && depthOf[str(target["starting_point"])] != "full")
		if limited := str(target["limited_by"]); limited != "" && !slices.Contains(LimitedBy, limited) {
			p.err("%s: limited_by must be one of %s", where, strings.Join(LimitedBy, ", "))
		} else if belowFull && limited == "" {
			p.err("%s: audited below full depth or skipped: say why in limited_by (%s)", where, strings.Join(LimitedBy, ", "))
		}
		if compute := target["compute"]; compute != nil {
			c := mapOf(compute)
			if !slices.Contains(ComputeLevels, str(c["level"])) {
				p.err("%s: compute.level must be one of %s", where, strings.Join(ComputeLevels, ", "))
			}
			if !slices.Contains(ComputeBasis, str(c["basis"])) {
				p.err("%s: compute.basis must be measured or estimated", where)
			}
		} else if str(target["importance"]) == "key" {
			p.add(final, "%s: compute is not set: what reproducing it from raw data needs (%s; measured or estimated)",
				where, strings.Join(ComputeLevels, ", "))
		}
		review := reviewOf(target)
		reviewed[str(review["status"])]++
		switch status := str(review["status"]); {
		case status == "":
			p.add(final, "%s: not reviewed with the user yet (review)", where)
		case !slices.Contains(Reviews, status):
			p.err("%s: review must be one of %s", where, strings.Join(Reviews, ", "))
		case status == "revised" && (!slices.Contains(Outcomes, str(review["from"])) || str(review["reason"]) == ""):
			p.err("%s: a revised outcome records the outcome it was (from) and the reason", where)
		case status == "dissent" && (str(review["user_view"]) == "" || str(review["reason"]) == ""):
			p.err("%s: a dissent records the user's view (user_view) and their reason", where)
		}
		// compare keeps the outcomes found before reading any other audit; a later change is a revision.
		if before := str(blind[id]); before != "" && before != outcome &&
			(str(review["status"]) != "revised" || str(review["from"]) != before) {
			p.err("%s: the outcome changed from %s after comparing with earlier audits: record it as "+
				"review: {status: revised, from: %s, reason: …}", where, before, before)
		}
	}
	// The depth on the scorecard is one the audit reached: at least one result starts there.
	if level := str(depth["level"]); slices.Contains(Depths, level) && attempted > 0 && !audited[level] {
		p.add(final, "paper.yaml: depth.level is %s, but no result was audited from there (see each target's starting_point): "+
			"record the depth the audit reached, and why in depth.reason", level)
	}
	if final {
		for _, item := range list(paper["assumptions"]) {
			if id := str(mapOf(item)["id"]); id != "" && !relied[id] {
				p.warn("paper.yaml: assumption %s: no target relies on it (a target's assumptions): name it there, or remove it", id)
			}
		}
		// Integrity rule 7: a revision or a dissent is an intervention too.
		recorded := map[string]int{}
		for _, item := range list(paper["interventions"]) {
			recorded[str(mapOf(item)["kind"])]++
		}
		for _, pair := range [][2]string{{"revised", "revision"}, {"dissent", "dissent"}} {
			status, kind := pair[0], pair[1]
			if reviewed[status] > recorded[kind] {
				p.warn("paper.yaml: interventions lists %d of kind %s, but %d outcome(s) are %s: record each one (what, when)",
					recorded[kind], kind, reviewed[status], status)
			}
		}
	}
	for _, item := range list(facts.Consistency["flags"]) {
		flag := mapOf(item)
		label := fmt.Sprintf("consistency.yaml: %s vs %s", str(flag["target"]), str(flag["attempt"]))
		if !slices.Contains(Resolutions, str(flag["resolution"])) {
			p.add(final, "%s: investigate the %s and set resolution (explained or unexplained) and explanation", label, str(flag["kind"]))
		} else if str(flag["explanation"]) == "" {
			p.err("%s: explanation is missing", label)
		}
	}
	return p
}

// checkFinding checks what a target says differs from the paper: what the paper found, what the audit
// found, why they differ and the most likely cause. Results that did not reproduce need one.
func checkFinding(p *Problems, final bool, where, outcome string, value any) {
	if value == nil {
		if slices.Contains(NeedFinding, outcome) {
			p.add(final, "%s: outcome %s: say what differs from the paper and why (finding: paper, audit, why, cause)", where, outcome)
		}
		return
	}
	finding, ok := value.(map[string]any)
	if !ok {
		p.err("%s: finding must be a mapping (paper, audit, why, cause)", where)
		return
	}
	for _, field := range []string{"paper", "audit", "why"} {
		if str(finding[field]) == "" {
			p.err("%s: finding.%s is missing", where, field)
		}
	}
	if !slices.Contains(Causes, str(finding["cause"])) {
		p.err("%s: finding.cause must be one of %s", where, strings.Join(Causes, ", "))
	}
}

// checkValues compares what a target reproduced with what the paper reports, under the same names. An
// exact or close outcome the numbers do not support is a warning, not an error: only the auditor knows
// what a reported number stands for (a threshold such as p < 0.01 is not a value to match).
func checkValues(p *Problems, where, outcome string, target map[string]any) {
	reported := mapOf(target["reported"])
	if len(reported) == 0 {
		if str(target["kind"]) == "number" {
			p.warn("%s: a number target records the paper's value in reported", where)
		}
		return
	}
	if outcome == "failed" {
		return
	}
	values := mapOf(mapOf(target["evidence"])["values"])
	names := make([]string, 0, len(reported))
	for name := range reported {
		names = append(names, name)
	}
	sort.Strings(names)
	var missing []string
	for _, name := range names {
		got, ok := values[name]
		if !ok {
			missing = append(missing, name)
			continue
		}
		want, isNumber := reported[name].(float64)
		have, alsoNumber := got.(float64)
		if !isNumber || !alsoNumber {
			continue
		}
		switch outcome {
		case "exact":
			if !equalAtPrecision(want, have) {
				p.warn("%s: outcome exact, but %s is %s against the reported %s: exact is equal at the reported precision",
					where, name, number(have), number(want))
			}
		case "close":
			if limit, declared := toleranceLimit(target["tolerance"], want); declared && math.Abs(have-want) > limit*(1+1e-9) {
				p.warn("%s: outcome close, but %s is %s against the reported %s, outside the declared tolerance",
					where, name, number(have), number(want))
			}
		}
	}
	if len(missing) > 0 {
		p.warn("%s: evidence.values has no %s: record what you got under the same names as reported",
			where, strings.Join(missing, ", "))
	}
}

func number(value float64) string { return strconv.FormatFloat(value, 'f', -1, 64) }

// equalAtPrecision: have rounds to want at the decimals want is written with (1.8 and 1.84, not 1.86).
func equalAtPrecision(want, have float64) bool {
	decimals := 0
	if _, fraction, found := strings.Cut(number(want), "."); found {
		decimals = len(fraction)
	}
	return strconv.FormatFloat(have, 'f', decimals, 64) == strconv.FormatFloat(want, 'f', decimals, 64)
}

// toleranceLimit is how far a value may be from the reported one under a numeric tolerance
// ({relative: 0.05}, {absolute: 0.1}); false for reported-precision.
func toleranceLimit(value any, reported float64) (float64, bool) {
	tolerance, ok := value.(map[string]any)
	if !ok || len(tolerance) != 1 {
		return 0, false
	}
	if relative, ok := tolerance["relative"].(float64); ok {
		return relative * math.Abs(reported), true
	}
	if absolute, ok := tolerance["absolute"].(float64); ok {
		return absolute, true
	}
	return 0, false
}

func defaultTolerance(value any) bool {
	if value == nil || value == "reported-precision" {
		return true
	}
	tolerance, ok := value.(map[string]any)
	if !ok || len(tolerance) != 1 {
		return false
	}
	relative, ok := tolerance["relative"].(float64)
	return ok && relative <= defaultRelativeTolerance
}

func reviewOf(target map[string]any) map[string]any {
	switch review := target["review"].(type) {
	case string:
		return map[string]any{"status": review}
	case map[string]any:
		return review
	}
	return map[string]any{}
}

func str(value any) string {
	switch v := value.(type) {
	case string:
		return v
	case nil:
		return ""
	case float64:
		if v == math.Trunc(v) {
			return fmt.Sprintf("%d", int64(v))
		}
		return fmt.Sprint(v)
	default:
		return fmt.Sprint(v)
	}
}

func integer(value any) (int, bool) {
	number, ok := value.(float64)
	if !ok || number != math.Trunc(number) {
		return 0, false
	}
	return int(number), true
}

func mapOf(value any) map[string]any {
	mapping, _ := value.(map[string]any)
	if mapping == nil {
		return map[string]any{}
	}
	return mapping
}

func list(value any) []any {
	items, _ := value.([]any)
	return items
}

// Canonical is how audit.json, SEAL.json and session.json are written: sorted
// keys, two-space indent, no HTML escaping, a final newline. The same facts
// always give the same bytes.
func Canonical(value any) ([]byte, error) {
	var buffer bytes.Buffer
	encoder := json.NewEncoder(&buffer)
	encoder.SetEscapeHTML(false)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(value); err != nil {
		return nil, err
	}
	return buffer.Bytes(), nil
}

// roundTrip turns any value into plain JSON values (maps, lists, float64), as
// audit.json reads back.
func roundTrip(value any) (any, error) {
	data, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	var out any
	err = json.Unmarshal(data, &out)
	return out, err
}

var doiPrefix = regexp.MustCompile(`(?i)^(?:https?://(?:dx\.)?doi\.org/|doi:\s*)`)

// NormalizeDOI turns a DOI, doi: name or doi.org link into the bare, lowercase DOI.
func NormalizeDOI(text string) (string, error) {
	doi := strings.ToLower(strings.TrimRight(strings.TrimSpace(doiPrefix.ReplaceAllString(strings.TrimSpace(text), "")), "."))
	if !doiPattern.MatchString(doi) {
		return "", fmt.Errorf("%q is not a DOI (10.NNNN/…)", text)
	}
	return doi, nil
}

// ProjectName is the default project of an audit: audit-SLUG.
func ProjectName(doi string) string {
	name := "audit-" + slug(doi)
	if len(name) > 64 {
		name = strings.TrimRight(name[:64], "-")
	}
	return name
}
