package audit

import (
	"fmt"
	"math"
	"slices"
	"sort"
	"strings"
)

var outcomeWeight = map[string]float64{"exact": 1, "close": 1, "consistent": 0.5, "inconsistent": 0, "failed": 0}

var outcomeTone = map[string]string{
	"exact": "good", "close": "good-soft", "consistent": "warning", "inconsistent": "critical",
	"failed": "critical-soft", "blocked": "neutral", "skipped": "neutral-soft",
}

var availabilityMeaning = map[string][]string{
	"data":        {"none or on request", "controlled access only", "processed data public", "raw data public with persistent ids"},
	"code":        {"none", "fragments or partial", "complete, does not run as published", "runs as published"},
	"environment": {"none", "tool names", "tool versions", "lockfile or container"},
	"methods":     {"key steps missing", "parameters mostly missing", "parameters mostly given", "fully specified"},
}

var availabilityLabel = map[string]string{
	"data": "Data availability", "code": "Code availability", "environment": "Environment", "methods": "Methods",
}

// BuildFacts is audit.json without its scores: the facts as recorded, as plain JSON values.
func BuildFacts(facts Facts) (map[string]any, error) {
	paper := facts.Paper
	meta := map[string]any{}
	for _, key := range []string{"doi", "title", "authors", "year", "journal", "license", "url"} {
		if value, ok := paper[key]; ok && value != nil {
			meta[key] = value
		}
	}
	availability := map[string]any{}
	for _, scale := range Availability {
		availability[scale] = mapOf(paper["availability"])[scale]
	}
	targets := []any{}
	for _, item := range facts.Targets {
		target := mapOf(item)
		kept := map[string]any{}
		for _, field := range TargetFields {
			if value, ok := target[field]; ok && value != nil {
				kept[field] = value
			}
		}
		targets = append(targets, kept)
	}
	// What score recorded itself wins over what the auditor wrote.
	auditor := map[string]any{}
	for key, value := range mapOf(paper["auditor"]) {
		auditor[key] = value
	}
	for _, key := range []string{"agent", "model", "resources"} {
		if value, ok := facts.Recorded[key]; ok && value != nil && value != "" {
			auditor[key] = value
		}
	}
	built := map[string]any{
		"audit":              AuditVersion,
		"rubric":             Rubric,
		"paper":              meta,
		"audited":            str(paper["audited"]),
		"auditor":            auditor,
		"depth":              mapOf(paper["depth"]),
		"pipeline":           paper["pipeline"],
		"availability":       availability,
		"availability_notes": mapOf(mapOf(paper["availability"])["notes"]),
		"artefacts":          orEmpty(paper["artefacts"]),
		"assumptions":        orEmpty(paper["assumptions"]),
		"interventions":      orEmpty(paper["interventions"]),
		"effort":             mapOf(paper["effort"]),
		"independence":       mapOf(paper["independence"]),
		"targets":            targets,
		"consistency": map[string]any{
			"attempts": orEmpty(facts.Consistency["attempts"]),
			"flags":    orEmpty(facts.Consistency["flags"]),
		},
	}
	out, err := roundTrip(built)
	if err != nil {
		return nil, err
	}
	return out.(map[string]any), nil
}

func orEmpty(value any) []any {
	if items := list(value); items != nil {
		return items
	}
	return []any{}
}

// Scorecard is audit.json: the facts, and the scores rubric 1 derives from them.
func Scorecard(facts Facts) (map[string]any, error) {
	built, err := BuildFacts(facts)
	if err != nil {
		return nil, err
	}
	scores, err := DeriveScores(built)
	if err != nil {
		return nil, err
	}
	built["scores"] = scores
	return built, nil
}

func round4(value float64) float64 { return math.Round(value*10000) / 10000 }

// DeriveScores applies rubric 1 to audit.json's facts (without "scores"). It
// is deterministic; Verify recomputes it to check a scorecard.
func DeriveScores(facts map[string]any) (map[string]any, error) {
	if rubric, _ := integer(facts["rubric"]); rubric != Rubric {
		return nil, fmt.Errorf("rubric %v is not one this codeflower knows (%d)", facts["rubric"], Rubric)
	}
	var targets, key []map[string]any
	for _, item := range list(facts["targets"]) {
		target := mapOf(item)
		targets = append(targets, target)
		if str(target["importance"]) == "key" {
			key = append(key, target)
		}
	}
	count := func(group []map[string]any) map[string]any {
		counts := map[string]any{}
		for _, outcome := range Outcomes {
			n := 0
			for _, target := range group {
				if str(target["outcome"]) == outcome {
					n++
				}
			}
			counts[outcome] = n
		}
		return counts
	}
	keyCounts, allCounts := count(key), count(targets)
	attempted := func(group []map[string]any) []map[string]any {
		var out []map[string]any
		for _, target := range group {
			if !slices.Contains(NotAttempted, str(target["outcome"])) {
				out = append(out, target)
			}
		}
		return out
	}
	share := func(part, whole int) any {
		if whole == 0 {
			return nil
		}
		return round4(float64(part) / float64(whole))
	}
	attemptedKey, attemptedAll := attempted(key), attempted(targets)
	reproducedKey := 0
	for _, target := range key {
		if slices.Contains(Reproduced, str(target["outcome"])) {
			reproducedKey++
		}
	}
	var agreement any
	if len(attemptedKey) > 0 {
		sum := 0.0
		for _, target := range attemptedKey {
			sum += outcomeWeight[str(target["outcome"])]
		}
		agreement = round4(sum / float64(len(attemptedKey)))
	}
	weak := map[string]bool{}
	points := 0
	for _, item := range list(facts["assumptions"]) {
		assumption := mapOf(item)
		switch str(assumption["impact"]) {
		case "none":
		case "minor":
			points++
		default:
			weak[str(assumption["id"])] = true
			points += 2
		}
	}
	leaning := 0
	for _, target := range attemptedAll {
		for _, id := range list(target["assumptions"]) {
			if weak[str(id)] {
				leaning++
				break
			}
		}
	}
	var completeness any
	if len(attemptedAll) > 0 {
		completeness = round4(1 - float64(leaning)/float64(len(attemptedAll)))
	}
	for _, item := range list(facts["interventions"]) {
		if kind := str(mapOf(item)["kind"]); kind != "revision" && kind != "dissent" {
			points++
		}
	}
	gaps := map[string]bool{}
	for _, target := range targets {
		for _, gap := range list(target["gaps"]) {
			gaps[str(gap)] = true
		}
	}
	points += len(gaps)
	for _, target := range key {
		if outcome := str(target["outcome"]); outcome == "blocked" || outcome == "failed" {
			points += 2
		}
	}
	band := EaseBands[len(EaseBands)-1]
	for i, limit := range EaseThresholds {
		if points <= limit {
			band = EaseBands[i]
			break
		}
	}

	keyIDs := map[string]bool{}
	for _, target := range key {
		keyIDs[str(target["id"])] = true
	}
	var codeLevels, dataLevels []string
	licenses := map[string]bool{}
	for _, item := range list(facts["artefacts"]) {
		artefact := mapOf(item)
		if !needed(artefact, keyIDs) {
			continue
		}
		switch str(artefact["kind"]) {
		case "code", "software":
			codeLevels = append(codeLevels, str(artefact["access"]))
			licenses[str(artefact["license"])] = true
		case "data":
			dataLevels = append(dataLevels, str(artefact["access"]))
		}
	}
	codeOpenness := worst(codeLevels, CodeAccess)
	if codeOpenness == "" {
		codeOpenness = "not-found"
	}
	var dataOpenness any
	if level := worst(dataLevels, DataAccess); level != "" {
		dataOpenness = level
	}
	licenseList := make([]any, 0, len(licenses))
	for _, license := range sortedKeys(licenses) {
		licenseList = append(licenseList, license)
	}
	openness := map[string]any{
		"code":        codeOpenness,
		"data":        dataOpenness,
		"licenses":    licenseList,
		"counts":      levelCounts(codeLevels, CodeAccess),
		"data_counts": levelCounts(dataLevels, DataAccess),
	}

	consistencyFacts := mapOf(facts["consistency"])
	flags := list(consistencyFacts["flags"])
	attempts := list(consistencyFacts["attempts"])
	unexplained := 0
	for _, item := range flags {
		if str(mapOf(item)["resolution"]) != "explained" {
			unexplained++
		}
	}
	status := "none"
	switch {
	case len(attempts) == 0:
	case len(flags) == 0:
		status = "agree"
	case unexplained > 0:
		status = "unexplained"
	default:
		status = "explained"
	}
	consistency := map[string]any{"status": status, "attempts": len(attempts), "flags": len(flags), "unexplained": unexplained}

	review := map[string]any{}
	for _, state := range Reviews {
		n := 0
		for _, target := range targets {
			if str(reviewOf(target)["status"]) == state {
				n++
			}
		}
		review[state] = n
	}

	headline := fmt.Sprintf("%d of %d key results reproduced", reproducedKey, len(key))
	var detail []string
	for _, outcome := range Reproduced {
		if n := keyCounts[outcome].(int); n > 0 {
			detail = append(detail, fmt.Sprintf("%d %s", n, outcome))
		}
	}
	if len(detail) > 0 {
		headline += " (" + strings.Join(detail, ", ") + ")"
	}
	for _, outcome := range Outcomes[2:] {
		n := keyCounts[outcome].(int)
		if n == 0 {
			continue
		}
		part := fmt.Sprintf("%d %s", n, outcome)
		if slices.Contains(NotAttempted, outcome) {
			reasons := map[string]bool{}
			for _, target := range key {
				if str(target["outcome"]) == outcome {
					for _, gap := range list(target["gaps"]) {
						reasons[str(gap)] = true
					}
				}
			}
			if len(reasons) > 0 {
				part += " (" + strings.Join(sortedKeys(reasons), ", ") + ")"
			}
		}
		headline += "; " + part
	}

	availability := mapOf(facts["availability"])
	level := func(scale string) int {
		n, ok := integer(availability[scale])
		if !ok {
			return -1
		}
		return n
	}
	var badges []any
	badge := func(label, state string) {
		badges = append(badges, map[string]any{"label": label, "status": state})
	}
	if level("data") >= 2 {
		badge("Data available", "good")
	}
	if level("code") >= 2 {
		badge("Code available", "good")
	}
	if level("code") == 3 {
		badge("Code runs as published", "good")
	}
	if len(key) > 0 && reproducedKey == len(key) {
		badge("Key results reproduced", "good")
	}
	if keyCounts["inconsistent"].(int) > 0 {
		badge("Key result inconsistent", "critical")
	}
	if slices.Contains(codeLevels, "proprietary") {
		badge("Proprietary software required", "warning")
	}
	if status == "unexplained" {
		badge("Unexplained differences from earlier audits", "critical")
	}
	if review["dissent"].(int) > 0 {
		badge("Auditor dissent", "warning")
	}
	if badges == nil {
		badges = []any{}
	}

	// Depth: what the audit set out to do, and how deep each attempted target went and why not deeper.
	depthCounts := map[string]any{}
	for _, level := range Depths {
		depthCounts[level] = 0
	}
	limitedCounts := map[string]any{}
	for _, target := range targets {
		outcome := str(target["outcome"])
		if level := depthOf[str(target["starting_point"])]; level != "" && !slices.Contains(NotAttempted, outcome) {
			depthCounts[level] = depthCounts[level].(int) + 1
		}
		if limited := str(target["limited_by"]); limited != "" {
			n, _ := limitedCounts[limited].(int)
			limitedCounts[limited] = n + 1
		}
	}
	depth := map[string]any{"level": str(mapOf(facts["depth"])["level"]), "reason": mapOf(facts["depth"])["reason"],
		"counts": depthCounts, "limited_by": limitedCounts}

	// Compute: what reproducing the key results (all, without key ones) from raw data needs.
	sized := key
	if len(sized) == 0 {
		sized = targets
	}
	computeLevel, measured, estimated := "", 0, 0
	computeCounts := map[string]any{}
	for _, target := range sized {
		c := mapOf(target["compute"])
		level := str(c["level"])
		if !slices.Contains(ComputeLevels, level) {
			continue
		}
		n, _ := computeCounts[level].(int)
		computeCounts[level] = n + 1
		if computeLevel == "" || slices.Index(ComputeLevels, level) > slices.Index(ComputeLevels, computeLevel) {
			computeLevel = level
		}
		if str(c["basis"]) == "measured" {
			measured++
		} else {
			estimated++
		}
	}
	compute := map[string]any{"level": nilIfEmpty(computeLevel), "measured": measured, "estimated": estimated,
		"counts": computeCounts}

	coverage := map[string]any{"key": share(len(attemptedKey), len(key)), "all": share(len(attemptedAll), len(targets))}
	scores := map[string]any{
		"headline":     headline,
		"counts":       map[string]any{"key": keyCounts, "all": allCounts},
		"reproduced":   map[string]any{"key": reproducedKey, "key_total": len(key)},
		"coverage":     coverage,
		"agreement":    agreement,
		"completeness": completeness,
		"ease":         map[string]any{"band": band, "points": points},
		"depth":        depth,
		"compute":      compute,
		"auditor":      AuditorLine(mapOf(facts["auditor"])),
		"availability": availability,
		"openness":     openness,
		"consistency":  consistency,
		"review":       review,
		"badges":       badges,
	}
	scores["rows"] = rows(scores, mapOf(facts["availability_notes"]), keyCounts, allCounts)
	out, err := roundTrip(scores)
	if err != nil {
		return nil, err
	}
	return out.(map[string]any), nil
}

// rows are the scorecard, in its fixed order, with what each value means: the
// report draws them as they are, and readers of audit.json get the same words.
func rows(scores, notes, keyCounts, allCounts map[string]any) []any {
	segments := func(counts map[string]any) []any {
		var out []any
		for _, outcome := range Outcomes {
			out = append(out, map[string]any{"name": outcome, "count": counts[outcome], "tone": outcomeTone[outcome]})
		}
		return out
	}
	total := func(counts map[string]any) int {
		n := 0
		for _, value := range counts {
			n += value.(int)
		}
		return n
	}
	keyNote := any(nil)
	if total(keyCounts) == 0 {
		keyNote = "the paper has no key results listed"
	}
	out := []any{
		map[string]any{"key": "key-results", "kind": "stacked", "label": "Key results", "segments": segments(keyCounts),
			"note": keyNote},
		map[string]any{"key": "all-results", "kind": "stacked", "label": "All results", "segments": segments(allCounts),
			"note": nil},
	}
	shareRow := func(key, label string, value any, note, missing string) map[string]any {
		row := map[string]any{"key": key, "kind": "bar", "label": label, "value": value, "max": 1, "status": nil,
			"display": nil, "note": note}
		if value == nil {
			row["note"] = missing
			return row
		}
		v := value.(float64)
		row["display"] = fmt.Sprintf("%d%%", int(math.Round(100*v)))
		row["status"] = shareStatus(v)
		return row
	}
	coverage := mapOf(scores["coverage"])
	out = append(out,
		shareRow("reproduced", "Reproduced (key)", scores["agreement"],
			"exact or close 1, consistent ½, inconsistent or failed 0, over the key results attempted",
			"no key result could be attempted"),
		shareRow("coverage", "Coverage (key)", coverage["key"], "key results attempted", "no key results"),
		shareRow("completeness", "Completeness", scores["completeness"],
			"results that did not need a major or untested assumption", "nothing was attempted"),
	)
	ease := mapOf(scores["ease"])
	easeSteps := []string{"very hard", "hard", "moderate", "easy"}
	band := str(ease["band"])
	out = append(out, map[string]any{"key": "ease", "kind": "steps", "label": "Ease", "steps": easeSteps,
		"value": slices.Index(easeSteps, band), "display": band,
		"status": map[string]string{"easy": "good", "moderate": "info", "hard": "warning", "very hard": "critical"}[band],
		"note":   fmt.Sprintf("%v points: assumptions, interventions, gaps and blocked or failed key results", ease["points"])})
	depth := mapOf(scores["depth"])
	depthCounts := mapOf(depth["counts"])
	depthNote := fmt.Sprintf("%v from raw data, %v from processed data, %v from the authors' results",
		depthCounts["full"], depthCounts["processed"], depthCounts["results"])
	if limited := mapOf(depth["limited_by"]); len(limited) > 0 {
		var parts []string
		for _, reason := range LimitedBy {
			if n, ok := limited[reason]; ok {
				parts = append(parts, fmt.Sprintf("%v %s", n, reason))
			}
		}
		depthNote += "; below full depth or skipped: " + strings.Join(parts, ", ")
	}
	if reason := str(depth["reason"]); reason != "" {
		depthNote += ": " + reason
	}
	level := str(depth["level"])
	depthRow := map[string]any{"key": "depth", "kind": "steps", "label": "Depth audited", "steps": Depths,
		"value": nil, "display": nil, "status": nil, "note": depthNote}
	if slices.Contains(Depths, level) {
		depthRow["value"] = slices.Index(Depths, level)
		depthRow["display"] = map[string]string{"full": "raw data", "processed": "processed", "results": "results"}[level]
	}
	compute := mapOf(scores["compute"])
	computeRow := map[string]any{"key": "compute", "kind": "steps", "label": "Compute needed", "steps": ComputeLevels,
		"value": nil, "display": nil, "status": nil, "note": "not estimated"}
	if level := str(compute["level"]); level != "" {
		computeRow["value"] = slices.Index(ComputeLevels, level)
		computeRow["display"] = level
		computeRow["note"] = fmt.Sprintf("to reproduce the key results from raw data; %v measured, %v estimated",
			compute["measured"], compute["estimated"])
	}
	out = append(out, depthRow, computeRow)
	availability := mapOf(scores["availability"])
	for _, scale := range Availability {
		row := map[string]any{"key": scale, "kind": "bar", "label": availabilityLabel[scale], "max": 3, "value": nil,
			"display": nil, "status": nil, "note": "not assessed"}
		if level, ok := integer(availability[scale]); ok && level >= 0 && level <= 3 {
			row["value"] = level
			row["display"] = fmt.Sprintf("%d / 3", level)
			row["status"] = []string{"critical", "warning", "info", "good"}[level]
			note := availabilityMeaning[scale][level]
			if extra := str(notes[scale]); extra != "" {
				note += ": " + extra
			}
			row["note"] = note
		}
		out = append(out, row)
	}
	openness := mapOf(scores["openness"])
	code := str(openness["code"])
	var licenses []string
	for _, license := range list(openness["licenses"]) {
		licenses = append(licenses, str(license))
	}
	note := "licences: " + strings.Join(licenses, ", ")
	if len(licenses) == 0 {
		note = "no licence"
	}
	if data := str(openness["data"]); data != "" {
		note += "; data: " + data
	}
	out = append(out, map[string]any{"key": "openness", "kind": "steps", "label": "Code openness", "steps": CodeAccess,
		"value": slices.Index(CodeAccess, code), "display": code,
		"status": map[string]string{"open-source": "good", "source-available": "info", "on-request": "warning",
			"proprietary": "critical", "not-found": "critical"}[code],
		"note": note})
	consistency := mapOf(scores["consistency"])
	state := str(consistency["status"])
	consistencySteps := []string{"unexplained", "explained", "agree"}
	row := map[string]any{"key": "consistency", "kind": "steps", "label": "Consistency", "steps": consistencySteps,
		"value": nil, "display": nil, "status": nil, "note": "no earlier audits of this paper"}
	if state != "none" {
		row["value"] = slices.Index(consistencySteps, state)
		row["display"] = state
		row["status"] = map[string]string{"agree": "good", "explained": "info", "unexplained": "critical"}[state]
		row["note"] = fmt.Sprintf("%v earlier audit(s), %v difference(s), %v unexplained",
			consistency["attempts"], consistency["flags"], consistency["unexplained"])
	}
	return append(out, row)
}

func shareStatus(value float64) string {
	switch {
	case value >= 0.8:
		return "good"
	case value >= 0.5:
		return "warning"
	}
	return "critical"
}

// needed: whether key targets need this artefact (one that names no targets is needed by all).
func needed(artefact map[string]any, keyIDs map[string]bool) bool {
	neededBy := list(artefact["needed_by"])
	if len(neededBy) == 0 {
		return true
	}
	for _, id := range neededBy {
		if keyIDs[str(id)] {
			return true
		}
	}
	return false
}

func worst(levels, order []string) string {
	best := ""
	for _, level := range levels {
		if best == "" || slices.Index(order, level) < slices.Index(order, best) {
			best = level
		}
	}
	return best
}

func levelCounts(levels, order []string) map[string]any {
	counts := map[string]any{}
	for _, level := range order {
		n := 0
		for _, have := range levels {
			if have == level {
				n++
			}
		}
		if n > 0 {
			counts[level] = n
		}
	}
	return counts
}

func sortedKeys(set map[string]bool) []string {
	keys := make([]string, 0, len(set))
	for key := range set {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}
