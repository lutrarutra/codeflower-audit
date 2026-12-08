package audit

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// Every value an audit records comes from its pipeline: a step writes what a
// target reproduced to results/<id>/values.json, a JSON object under the
// names of the target's `reported` values. Load reads it into
// evidence.values, so nobody types a number in; codeflower-repro freeze keeps
// a reference copy of each (expected/reference/results/<id>/values.json), so
// the packed pipeline carries the values themselves and not only their
// checksums; check --final compares the facts with those copies in the
// archive, and verify with those in the sealed pipeline/.

// ValuesFile is the name of the file a step writes a target's values to.
const ValuesFile = "values.json"

// ValuesPath is where the pipeline writes a target's values, relative to it.
func ValuesPath(id string) string { return "results/" + id + "/" + ValuesFile }

// referenceValues is where freeze keeps the copy of a target's values in the pipeline.
func referenceValues(id string) string { return "expected/reference/" + ValuesPath(id) }

// ParseValues reads a values.json: one JSON object of names to numbers,
// strings, booleans or null.
func ParseValues(data []byte) (map[string]any, error) {
	var values map[string]any
	if err := json.Unmarshal(data, &values); err != nil || values == nil {
		return nil, fmt.Errorf("not a JSON object of names to values")
	}
	for name, value := range values {
		switch value.(type) {
		case float64, string, bool, nil:
		default:
			return nil, fmt.Errorf("%s is not a number, string, boolean or null", name)
		}
	}
	return values, nil
}

func sameValues(a, b map[string]any) bool {
	left, err1 := Canonical(a)
	right, err2 := Canonical(b)
	return err1 == nil && err2 == nil && bytes.Equal(left, right)
}

// fillValues puts each target's values from the pipeline folder that
// paper.yaml names (pipeline:) into its evidence: values, and the path when
// none is given. Values written by hand that differ, and a values file that
// cannot be read, are kept as problems for Validate.
func fillValues(facts *Facts) {
	pipeline := str(facts.Paper["pipeline"])
	if pipeline == "" {
		return
	}
	for _, item := range facts.Targets {
		target, ok := item.(map[string]any)
		if !ok || str(target["id"]) == "" {
			continue
		}
		id := str(target["id"])
		file := filepath.Join(pipeline, filepath.FromSlash(ValuesPath(id)))
		data, err := os.ReadFile(file)
		if err != nil {
			continue
		}
		where := "targets.yaml: " + id
		values, err := ParseValues(data)
		if err != nil {
			facts.valueProblems = append(facts.valueProblems, fmt.Sprintf("%s: %s: %v", where, file, err))
			continue
		}
		evidence, _ := target["evidence"].(map[string]any)
		if evidence == nil {
			evidence = map[string]any{}
			target["evidence"] = evidence
		}
		if typed := mapOf(evidence["values"]); len(typed) > 0 && !sameValues(typed, values) {
			facts.valueProblems = append(facts.valueProblems, fmt.Sprintf("%s: evidence.values are not what the pipeline wrote in %s: "+
				"leave evidence.values out of targets.yaml; check and score read them from that file", where, file))
		}
		evidence["values"] = values
		if str(evidence["path"]) == "" {
			evidence["path"] = ValuesPath(id)
		}
	}
}

// needsValues: a target whose values a reader can check against the pipeline:
// it was attempted, and it has values the paper reports or the audit records.
func needsValues(target map[string]any) bool {
	outcome := str(target["outcome"])
	if outcome == "" || outcome == "failed" || slices.Contains(NotAttempted, outcome) {
		return false
	}
	return len(mapOf(target["reported"])) > 0 || len(mapOf(mapOf(target["evidence"])["values"])) > 0
}

// valuesProblems compares each target's evidence.values with the copy of
// results/<id>/values.json a packed pipeline holds. reference gives that copy
// (nil when there is none), written tells whether the pipeline writes the
// file at all (expected/checksums.tsv), and again says what to do about a
// difference.
func valuesProblems(targets []any, reference func(id string) []byte, written func(id string) bool, where, again string) []string {
	var problems []string
	for _, item := range targets {
		target := mapOf(item)
		id := str(target["id"])
		if id == "" || !needsValues(target) {
			continue
		}
		path := ValuesPath(id)
		data := reference(id)
		switch {
		case data == nil && !written(id):
			names := make([]string, 0)
			for name := range mapOf(target["reported"]) {
				names = append(names, name)
			}
			slices.Sort(names)
			under := " of evidence.values"
			if len(names) > 0 {
				under = " of reported (" + strings.Join(names, ", ") + ")"
			}
			problems = append(problems, fmt.Sprintf("targets.yaml: %s: the pipeline in %s does not write %s: add a step that writes "+
				"what it reproduced there, under the names%s, then %s", id, where, path, under, again))
		case data == nil:
			problems = append(problems, fmt.Sprintf("targets.yaml: %s: the pipeline in %s has no reference copy of %s: "+
				"freeze again with a codeflower-repro that keeps one of every %s, then pack again", id, where, path, ValuesFile))
		default:
			values, err := ParseValues(data)
			if err != nil {
				problems = append(problems, fmt.Sprintf("targets.yaml: %s: %s in %s: %v", id, path, where, err))
			} else if !sameValues(values, mapOf(mapOf(target["evidence"])["values"])) {
				problems = append(problems, fmt.Sprintf("targets.yaml: %s: evidence.values are not the values the pipeline in %s wrote "+
					"in %s: %s", id, where, path, again))
			}
		}
	}
	return problems
}
