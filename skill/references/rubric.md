# The audit rubric (rubric 1)

You record facts with these vocabularies; `codeflower-audit score` derives the scores and writes them, each with what it means, into
`audit.json` (`scores.rows` is the scorecard). The same
words mean the same thing in every field: when in doubt, pick the lower level and say why in a note.

## Availability (paper.yaml `availability`, 0-3 each)

| Scale | 0 | 1 | 2 | 3 |
|---|---|---|---|---|
| `data` | none, or "on request" | controlled access only (dbGaP, EGA, a data use agreement) | processed data public (count matrices, tables) | raw data public with persistent ids (GEO/SRA, ENA, Zenodo DOI) |
| `code` | none | fragments, or scripts for some steps | complete but does not run as published (missing files, broken paths, unpinned breaking versions) | runs as published, with at most trivial fixes |
| `environment` | none | tool names | tool versions | a lockfile, environment file or container |
| `methods` | key steps missing | steps named, parameters mostly missing | parameters mostly given | fully specified: someone could redo it from the text |

Example: a paper with GEO accession for raw reads, a GitHub repo whose notebooks need two path
fixes, `sessionInfo()` in the supplement and a methods section without clustering resolution:
data 3, code 2, environment 2, methods 2.

## Artefacts (paper.yaml `artefacts`)

`{id, kind: code|data|software, name, url, access, license, evidence, needed_by: [target ids]}`.
`needed_by` empty means every target needs it.

- Code and software `access`, most to least open: `open-source` (an OSI licence: MIT, BSD, Apache,
  GPL …), `source-available` (public but no licence, or non-commercial/academic-only), `on-request`,
  `proprietary` (closed software that is required: MATLAB toolboxes, SAS, Prism, FlowJo, a vendor
  pipeline), `not-found` (none mentioned, dead link, "available" pointing to nothing). Free tools that
  are themselves open (R, Python, Seurat, scanpy) are not listed: list software only when it is closed
  or hard to get.
- Data `access`: `open`, `registration` (free account), `controlled` (approval needed), `on-request`,
  `not-found`.
- `license`: an SPDX id (`MIT`, `GPL-3.0-only`, `CC-BY-4.0`, `CC0-1.0`), `none` or `custom`.

Code openness on the scorecard is the least open code or software artefact the key targets need;
`not-found` when the paper has no code.

## Targets (targets.yaml)

| Field | Values |
|---|---|
| `id` | from the paper's labels: `fig2b`, `table1`, `claim-3` (lowercase, digits, dashes) |
| `kind` | `figure`, `table`, `number`, `claim` |
| `where`, `statement` | where it is (Fig. 2B, Results p. 5) and what it shows, in one line |
| `importance` | `key` (backs a claim in the abstract) or `supporting` |
| `reported` | the paper's values: `{clusters: 8, hr: 1.8, p: 0.003}` |
| `tolerance` | `reported-precision` (default: equal at the precision the paper reports), `{relative: 0.01}`, `{absolute: 0.1}`. Anything looser than 1% relative needs `tolerance_reason`, decided before you compare |
| `starting_point` | `raw`, `processed`, `author-intermediate`, `reported-values` (from furthest to nearest the result) |
| `method_source` | `paper`, `author-code`, `assumed` (with `assumptions: [A1, …]`) |
| `outcome` | see below |
| `limited_by` | why it was done below full depth or skipped: `resources`, `time`, `data-access`, `choice`, `paper` |
| `compute` | `{level, basis, note}`: what reproducing it from raw data needs (see Depth and compute) |
| `gaps` | `data-unavailable`, `data-controlled-access`, `data-broken-link`, `data-license-restrictive`, `code-missing`, `code-broken`, `code-no-license`, `code-restrictive-license`, `proprietary-software-required`, `parameter-unspecified`, `version-unspecified`, `randomness-unseeded`, `compute-too-large`, `results-differ`, `other` |
| `finding` | what differs from the paper and why: `{paper, audit, why, cause}` (see below). Required for `consistent`, `inconsistent` and `failed`; for `close` where the difference matters |
| `evidence` | `{path: results/fig2b/x.tsv, report: fig2b, note: …}` (`path` is a result the pipeline writes, `results/<id>/values.json` by default; `values` are read from `results/<id>/values.json`, which a step of the pipeline writes under the same names as `reported`: never type them; `check` compares them with `reported`; `report` is the key of its section in the report, the target's id by default) |
| `review` | `agreed`, `{status: revised, from, reason}`, `{status: dissent, user_view, reason}` |

### Outcomes

| Outcome | When |
|---|---|
| `exact` | every reported value equal at the reported precision; a figure shows the same thing with the same numbers |
| `close` | within the declared tolerance |
| `consistent` | the same conclusion (direction, significance, qualitative shape) but numbers outside the tolerance |
| `inconsistent` | a different conclusion: the effect is gone, reversed, or not significant where the paper says it is |
| `failed` | attempted, but you could not produce it (name the gaps) |
| `blocked` | not attempted because of a gap (controlled data, proprietary software …) |
| `skipped` | out of scope, agreed with the user at checkpoint 1 (compute, irrelevance) |

### Findings

A result that did not reproduce says, in its `finding`, what the paper reports (`paper`), what the audit
found (`audit`), why they differ and what supports that (`why`), and the most likely `cause`:

| Cause | When |
|---|---|
| `method-unspecified` | the paper does not say exactly how (a parameter, test, gene set, selection); the result depends on the auditor's choice |
| `software-versions` | other versions of the software than the paper used give another result |
| `randomness` | an unseeded step: reruns differ |
| `data-differs` | the published data differ from what the paper describes (counts, filtering, versions) |
| `data-missing` | what the result needs is not published, so it could only be approximated or not tested |
| `paper-inconsistent` | the paper contradicts itself: text, figures, tables or supplements disagree |
| `not-reproduced` | the method as described, on the published data, gives another result, and nothing above explains it |
| `unknown` | the auditor could not tell |

The report draws the findings first, right under the scorecard (`add_findings`), and the `exact` and
`close` results as one table (`add_reproduced`).

A p-value of 0.03 against a reported p < 0.01 with the same direction is `consistent`; against a
reported p < 0.05 it is `close` or `exact`. A UMAP is never compared by its look alone: compare the
numbers behind it (cluster count, sizes, marker genes).

## Depth and compute

- `depth` in paper.yaml: `{level: full|processed|results, reason}`, agreed with the user at checkpoint 1.
  `full` starts from raw data, `processed` from deposited processed data, `results` from the authors'
  intermediate or final tables. A target's own depth follows from its `starting_point` (`raw` full,
  `processed` processed, `author-intermediate` and `reported-values` results).
- `limited_by` on a target done below full depth, or skipped: `resources` (this sandbox and its batch jobs
  are too small), `time`, `data-access` (raw data not public or not reachable), `choice` (agreed to leave
  it out), `paper` (the paper itself starts there, e.g. it publishes no raw data step).
- `compute` on every key target: what reproducing it **from raw data** needs, whatever depth you audited
  it at. `basis: measured` when you ran it from raw data (Snakemake benchmarks, job records), else
  `estimated` from the methods (tools, data size, the paper's own statement). Levels:

  | Level | Roughly |
  |---|---|
  | `laptop` | up to 8 cores and 16 GB, a few hours |
  | `workstation` | a powerful computer: up to 64 cores and 256 GB, about a day |
  | `gpu` | needs a GPU (one, or a few on one machine) |
  | `cluster` | hundreds of core-hours, many nodes or many GPUs |
  | `supercomputer` | far beyond: national facilities, months of a cluster |

  The scorecard shows the highest level among the key targets. It is not good or bad: it tells readers
  what they need to redo the work, and does not count in the other scores.
- The auditor's agent, model and resources are recorded by `codeflower-audit score`, not by you.

## Assumptions and interventions (paper.yaml)

- `assumptions`: `{id: A1, what, why, alternatives_tried: [...], impact: none|minor|major|unknown}`.
  `impact` from a sensitivity rerun with the alternatives: `none` (same outcome), `minor` (same
  outcome, values move), `major` (the outcome changes), `unknown` (not tested: the only impact allowed
  without `alternatives_tried`). Every assumption is named by the targets that rely on it.
- `interventions`: `{kind: download|access|fix|revision|dissent|other, what, when}`: every time the
  user had to act.

## Derived scores (what `codeflower-audit score` computes)

- **Headline**: "N of M key results reproduced (exact, close), then the other outcomes".
- **Reproduced (agreement)**: mean over attempted key targets of exact/close 1, consistent 0.5,
  inconsistent/failed 0.
- **Coverage**: attempted ÷ all, for key targets (scorecard) and all targets.
- **Completeness**: share of attempted targets that rely on no `major` or `unknown` assumption.
- **Ease**: points = assumptions (none 0, minor 1, major or unknown 2) + interventions (not counting
  revisions and dissents) + distinct gap codes + 2 per blocked or failed key target. 0-2 easy, 3-6
  moderate, 7-12 hard, more very hard.
- **Consistency**: `none` (no earlier audits), `agree`, `explained` (all flags explained),
  `unexplained`. Earlier audits are compared only after this audit's own outcomes are reviewed
  (`codeflower-audit compare` refuses before); the outcomes then are kept as `independence.blind_outcomes`,
  and one changed afterwards is a `revised` review from its blind outcome.
