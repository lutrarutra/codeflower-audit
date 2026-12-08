package audit

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strings"

	"golang.org/x/net/html"

	tarball "github.com/lutrarutra/codeflower-audit/internal/archive"
)

// What must hold before sealing beyond the facts and a safe report: the report
// says what the facts say, the packed pipeline backs them, and the plan is
// concluded. These are the parts of the skill's review before sealing
// (references/pre-seal.md) that a program can decide; check --final and seal
// run them, verify does not (a sealed folder is checked by its hashes).

// Keys of the report's blocks that the skill's scorecard.py draws from
// audit.json (storyteller gives a section the id s-KEY, any other block b-KEY).
const (
	scorecardBlock     = "b-audit-scorecard"
	findingsSection    = "s-audit-findings"
	reproducedSection  = "s-audit-reproduced"
	consistencySection = "s-audit-consistency"
	planBlock          = "b-audit-plan"
	summaryBlock       = "b-summary"
)

// Outcomes the report lists under "What differs from the paper", as scorecard.py's findings() does.
var listedAsFinding = []string{"inconsistent", "failed", "blocked", "consistent", "close"}

// reportPage is a report's elements by id, and whether it is still a draft.
type reportPage struct {
	byID  map[string]*html.Node
	draft bool
	root  *html.Node
}

func parseReport(page []byte) (*reportPage, error) {
	root, err := html.Parse(bytes.NewReader(page))
	if err != nil {
		return nil, err
	}
	report := &reportPage{byID: map[string]*html.Node{}, root: root}
	var walk func(*html.Node)
	walk = func(node *html.Node) {
		if node.Type == html.ElementNode {
			if id := attr(node, "id"); id != "" {
				report.byID[id] = node
			}
			if slices.Contains(strings.Fields(attr(node, "class")), "cf-pill-draft") {
				report.draft = true
			}
		}
		for child := node.FirstChild; child != nil; child = child.NextSibling {
			walk(child)
		}
	}
	walk(root)
	return report, nil
}

// text is what a reader sees of a node: its text without scripts and styles,
// and without the blocks named in skip.
func (r *reportPage) text(node *html.Node, skip ...string) string {
	var out strings.Builder
	var walk func(*html.Node)
	walk = func(node *html.Node) {
		switch node.Type {
		case html.TextNode:
			out.WriteString(node.Data)
			out.WriteByte(' ')
		case html.ElementNode:
			name := strings.ToLower(node.Data)
			if name == "script" || name == "style" || slices.Contains(skip, attr(node, "id")) {
				return
			}
		}
		for child := node.FirstChild; child != nil; child = child.NextSibling {
			walk(child)
		}
	}
	walk(node)
	return out.String()
}

// drawnFrom: the block is in the report and carries the mark of this audit.json.
func (r *reportPage) drawnFrom(id, mark string) bool {
	node := r.byID[id]
	return node != nil && strings.Contains(r.text(node), mark)
}

var notSlug = regexp.MustCompile(`[^a-zA-Z0-9]+`)

// slugify is storyteller's: how it turns a section's key into its id.
func slugify(text string) string {
	slug := strings.ToLower(strings.Trim(notSlug.ReplaceAllString(text, "-"), "-"))
	if slug == "" {
		return "section"
	}
	return slug
}

// ReportContentProblems checks that a report says what the audit's facts say:
// it is final, its fixed blocks are drawn from this audit.json (mark is
// Mark(audit.json)), it has a summary, every result that differs has the
// section its finding links to, and every skipped result is named.
func ReportContentProblems(page []byte, facts Facts, mark string) []string {
	report, err := parseReport(page)
	if err != nil {
		return []string{fmt.Sprintf("not HTML: %v", err)}
	}
	var problems []string
	add := func(format string, args ...any) { problems = append(problems, fmt.Sprintf(format, args...)) }
	if !report.drawnFrom(scorecardBlock, mark) {
		// Nothing below can be trusted against a scorecard drawn from other facts.
		return []string{"the scorecard is missing or older than audit.json: redraw it (add_scorecard) and finalize the report"}
	}
	if report.draft {
		add("the report is still a draft: finalize it (report.finalize())")
	}
	if !report.drawnFrom(findingsSection, mark) {
		add("\"What differs from the paper\" is missing or older than audit.json: redraw it (add_findings) and finalize the report")
	}
	if !report.drawnFrom(reproducedSection, mark) {
		add("\"Reproduced as reported\" is missing or older than audit.json: redraw it (add_reproduced) and finalize the report")
	}
	if compared := mapOf(facts.Paper["independence"])["compared"]; compared != nil && compared != false && compared != "" &&
		!report.drawnFrom(consistencySection, mark) {
		add("\"Other audits of this paper\" is missing or older than audit.json: redraw it (add_consistency) and finalize the report")
	}
	if report.byID[summaryBlock] == nil {
		add("no summary: say in a few sentences what reproduced, what did not and the main reasons (report.summary)")
	}
	// What the reader finds outside the blocks drawn from audit.json: the auditor's own sections.
	written := strings.ToLower(report.text(report.root, scorecardBlock, findingsSection, reproducedSection, consistencySection, planBlock))
	for _, item := range facts.Targets {
		target := mapOf(item)
		id, outcome := str(target["id"]), str(target["outcome"])
		switch {
		case outcome == "skipped":
			if !regexp.MustCompile(`(^|[^a-z0-9-])` + regexp.QuoteMeta(id) + `($|[^a-z0-9-])`).MatchString(written) {
				add("%s (skipped) is not in the report: name it under \"Not attempted\", with why it was left out", id)
			}
		case slices.Contains(listedAsFinding, outcome) && (outcome != "close" || target["finding"] != nil):
			section := str(mapOf(target["evidence"])["report"])
			if section == "" {
				section = id
			}
			key := slugify(section)
			if report.byID["s-"+key] == nil && report.byID["b-"+key] == nil {
				add("%s (%s): its finding links to the section %q, which is not in the report: write it "+
					"(report.section(%q, …)), or name the section it is in with evidence.report", id, outcome, key, key)
			}
		}
	}
	return problems
}

// Files of a packed pipeline the checks read.
const (
	pipelineConfig   = "workflow/config.yaml"
	pipelineExpected = "expected/checksums.tsv"
)

// PipelineProblems checks the packed pipeline against the facts: every
// parameter in workflow/config.yaml has a comment (integrity rule 1: where it
// comes from), every result a target gives as evidence is one the pipeline
// writes and `codeflower reproduce` compares (expected/checksums.tsv), and
// every value the audit records is the one the pipeline wrote in
// results/<id>/values.json (see values.go).
func PipelineProblems(archive string, facts Facts) []string {
	names := []string{pipelineConfig, pipelineExpected}
	for _, item := range facts.Targets {
		if id := str(mapOf(item)["id"]); id != "" {
			names = append(names, referenceValues(id))
		}
	}
	files, err := tarball.ReadFiles(archive, 8<<20, names...)
	if err != nil {
		return []string{fmt.Sprintf("paper.yaml: archive %s: %v", archive, err)}
	}
	var problems []string
	if bare := UncommentedParameters(files[pipelineConfig]); len(bare) > 0 {
		shown := bare
		more := ""
		if len(shown) > 8 {
			shown, more = shown[:8], fmt.Sprintf(" and %d more", len(bare)-8)
		}
		problems = append(problems, fmt.Sprintf("%s: %s in the pipeline: no comment on %s%s: say where each parameter comes from "+
			"(the paper's section, the authors' file and line, or an assumption's id), then freeze and pack again",
			archive, pipelineConfig, strings.Join(shown, ", "), more))
	}
	results := expectedResults(files[pipelineExpected])
	problems = append(problems, valuesProblems(facts.Targets,
		func(id string) []byte { return files[referenceValues(id)] },
		func(id string) bool { return slices.Contains(results, ValuesPath(id)) },
		"the archive "+archive, "run the pipeline, score, freeze and pack again")...)
	if len(results) == 0 {
		return problems
	}
	for _, item := range facts.Targets {
		target := mapOf(item)
		outcome := str(target["outcome"])
		path := strings.TrimPrefix(str(mapOf(target["evidence"])["path"]), "./")
		if path == "" || outcome == "failed" || slices.Contains(NotAttempted, outcome) {
			continue
		}
		// Given from the workspace (pipelines/NAME/results/…) or from the pipeline folder (results/…).
		inside := path
		if at := strings.Index(path, "/results/"); at >= 0 {
			inside = path[at+1:]
		}
		folder := strings.TrimSuffix(inside, "/") + "/"
		if !slices.ContainsFunc(results, func(result string) bool { return result == inside || strings.HasPrefix(result, folder) }) {
			problems = append(problems, fmt.Sprintf("targets.yaml: %s: evidence.path %s is not a result of the packed pipeline (%s): "+
				"point it at what the pipeline writes under results/%s/, then freeze and pack again",
				str(target["id"]), path, pipelineExpected, str(target["id"])))
		}
	}
	return problems
}

func expectedResults(data []byte) []string {
	reader := csv.NewReader(bytes.NewReader(data))
	reader.Comma, reader.FieldsPerRecord, reader.LazyQuotes = '\t', -1, true
	rows, err := reader.ReadAll()
	if err != nil || len(rows) < 2 {
		return nil
	}
	column := slices.Index(rows[0], "path")
	if column < 0 {
		return nil
	}
	var paths []string
	for _, row := range rows[1:] {
		if column < len(row) && row[column] != "" {
			paths = append(paths, row[column])
		}
	}
	return paths
}

var yamlKey = regexp.MustCompile(`^(?:-\s+)*("[^"]*"|'[^']*'|[^\s#:"'\[{][^:]*?)\s*:(?:\s+|$)`)

// UncommentedParameters lists the values of a config.yaml that no comment
// covers, as "name (line N)". A value is covered by a comment on its own line,
// by a comment line above it (which covers the lines that follow up to the
// next blank line or the end of that block), or by a comment on the key it is
// under. It reads the file line by line, as its author wrote it.
func UncommentedParameters(config []byte) []string {
	type parent struct {
		indent  int
		name    string
		covered bool
	}
	var (
		bare    []string
		parents []parent
		pending bool // a comment line directly above
		group   = -1 // the indent of the block a comment line above covers
		scalar  = -1 // the indent of the key of a block scalar (|, >) being skipped
	)
	for number, raw := range strings.Split(string(config), "\n") {
		line := strings.TrimRight(raw, " \t\r")
		trimmed := strings.TrimLeft(line, " ")
		indent := len(line) - len(trimmed)
		if trimmed == "" {
			pending, group = false, -1
			continue
		}
		if scalar >= 0 {
			if indent > scalar {
				continue
			}
			scalar = -1
		}
		if strings.HasPrefix(trimmed, "#") {
			pending = true
			continue
		}
		if trimmed == "---" || trimmed == "..." {
			pending, group = false, -1
			continue
		}
		body, comment := splitComment(trimmed)
		item := body == "-" || strings.HasPrefix(body, "- ")
		for len(parents) > 0 {
			last := parents[len(parents)-1]
			// A list may sit at its key's own indent.
			if last.indent < indent || (item && last.indent == indent) {
				break
			}
			parents = parents[:len(parents)-1]
		}
		if group >= 0 && indent < group {
			group = -1
		}
		if pending {
			pending, group = false, indent
		}
		covered := comment != "" || group >= 0
		name := ""
		if len(parents) > 0 {
			covered = covered || parents[len(parents)-1].covered
			name = parents[len(parents)-1].name
		}
		key := yamlKey.FindStringSubmatch(body)
		if key != nil {
			name = strings.Trim(key[1], `"'`)
		} else if !item {
			continue // the rest of a value written over several lines
		}
		value := body
		if key != nil {
			value = strings.TrimSpace(body[len(key[0]):])
		}
		if key != nil && value == "" || body == "-" {
			parents = append(parents, parent{indent: indent, name: name, covered: covered})
			continue
		}
		if strings.HasPrefix(value, "|") || strings.HasPrefix(value, ">") {
			scalar = indent
		}
		if !covered {
			if name == "" {
				name = "a value"
			}
			bare = append(bare, fmt.Sprintf("%s (line %d)", name, number+1))
		}
	}
	return bare
}

// splitComment cuts a YAML line at its comment: a # at the start or after a
// space, outside quotes.
func splitComment(line string) (body, comment string) {
	quote := byte(0)
	for i := 0; i < len(line); i++ {
		switch c := line[i]; {
		case quote != 0:
			if c == quote {
				quote = 0
			}
		case c == '"' || c == '\'':
			quote = c
		case c == '#' && (i == 0 || line[i-1] == ' ' || line[i-1] == '\t'):
			return strings.TrimRight(line[:i], " \t"), strings.TrimSpace(line[i+1:])
		}
	}
	return line, ""
}

// PlanProblems checks the plan kept in Roots (as RootsPlan gives it) before it
// is sealed: every line of work that was started is concluded, and the report
// shows the plan. A nil plan (no Roots here, or no ideas) has no problems.
func PlanProblems(facts Facts, plan []byte) []string {
	if plan == nil {
		return nil
	}
	var tree struct {
		Ideas []struct {
			ID     float64 `json:"id"`
			Title  string  `json:"title"`
			Status string  `json:"status"`
		} `json:"ideas"`
	}
	if err := json.Unmarshal(plan, &tree); err != nil {
		return []string{fmt.Sprintf("the plan in Roots: %v", err)}
	}
	var problems []string
	for _, idea := range tree.Ideas {
		if idea.Status == "active" || idea.Status == "blocked" {
			problems = append(problems, fmt.Sprintf("Roots: idea #%d %q is still %s: conclude it before sealing "+
				"(codeflower-roots conclude %d TEXT --done; for work given up, say why and then update %d --status dropped)",
				int(idea.ID), idea.Title, idea.Status, int(idea.ID), int(idea.ID)))
		}
	}
	report := str(facts.Paper["report"])
	if page, err := os.ReadFile(report); err == nil {
		if parsed, err := parseReport(page); err == nil && parsed.byID[planBlock] == nil {
			problems = append(problems, report+": \"How the audit went\" is missing: draw the plan (add_plan) and finalize the report")
		}
	}
	return problems
}
