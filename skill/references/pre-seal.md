# The review before sealing

A sealed audit is public and cannot be corrected quietly: a later fix is a new seal that names the one it
replaces. So before `codeflower-audit seal`, check the finished audit once as its first critical reader
would: the facts against the evidence, the report against the facts, the pipeline against both, and all of
it against the [integrity rules](integrity.md).

`codeflower-audit check --final` decides what a program can decide. The rest is below, and only you can do
it. Neither replaces the other: a report can pass every check and still say something the results do not
show.

## How to do it

1. Run `codeflower-audit check --final`. Fix every error. **Answer every warning**: fix what it points at,
   or say in the chat why it stands (a reported `p: 0.01` that is a threshold, not a value to match). The
   last error left is that the review is missing.
2. Run `codeflower-audit review`. It writes `audit/pre-seal.yaml`: the items below, each with what it asks.
3. Read again, from the files and not from memory: `audit/targets.yaml`, `audit/paper.yaml`, the report as
   it is written (`reports/audit/` HTML, or its `.report/` source), and the pipeline's
   `workflow/config.yaml`. Open the result files the evidence points at.
4. Go through the items in order. Where one does not hold, fix it at its source: a wrong fact in the
   YAML, a wrong sentence in the report script, a parameter in the pipeline. Never edit `audit.json` or
   the report's HTML. After a fix: `codeflower-audit score` when a fact changed, redraw the fixed blocks
   (`add_scorecard`, `add_findings`, `add_reproduced`, `add_consistency`, `add_plan`), finalize the
   report, print it again (`storyteller pdf`), and pack again when the pipeline changed. A fix that changes an outcome is a revision: it goes
   back to the user first (step 7 of the workflow), with `review: {status: revised, …}`.
5. Give each item its `status` in `audit/pre-seal.yaml`, only after you checked it:

   ```yaml
   summary-matches:
     status: fixed          # ok, fixed or n/a
     note: the summary said 5 of 6 key results; the scorecard says 4 of 6
   ```

   `ok`: it holds. `fixed`: it did not and you fixed it; the note says what. `n/a`: it does not apply to
   this audit (no findings, no assumptions); the note says why. An item that does not hold and cannot be
   fixed is not `ok`: tell the user, and do not seal until you have agreed what to do.
6. Run `codeflower-audit review` again. It records which `audit.json`, report and pipeline archive you
   reviewed, once every item has a status and `check --final` has nothing else left. `seal` refuses an
   audit without that record. When one of the three changes afterwards, check again the items the change
   touches, update their status, and run it once more.
7. Tell the user what the review found, in a few lines: what you fixed, and which warnings stand and why.
   The record is sealed with the audit (`provenance/session.json`), and so is this chat.

## What `check --final` already decides

Do not redo these by hand; fix what it reports.

- The facts use the rubric's words; every target has an outcome and a review; every result that differs
  has a finding; revisions and dissents are recorded; an outcome changed after `compare` is a revision.
- `depth.level` is a depth at least one result was audited from; an assumption's `impact` other than
  `unknown` lists the alternatives that were rerun.
- `audit.json` is current. The report is final, safe, and its scorecard, findings, reproduced results and
  comparison with other audits were drawn from this `audit.json`; it has a summary, the section each
  finding links to, and names every skipped result. Its PDF beside it was printed after its last change.
- Every parameter in the pipeline's `workflow/config.yaml` has a comment; every `evidence.path` is a result
  the packed pipeline writes; every value the audit records (each attempted target with `reported` or
  `evidence.values`) is the one the packed pipeline wrote in `results/<id>/values.json`, as its reference
  copy in the archive shows; no line of work in Roots is still active or blocked, and the report shows
  the plan.
- The review below is recorded (`audit/pre-seal.yaml`) for the `audit.json`, report and archive as they
  are now.
- As warnings: an `exact` or `close` outcome whose values say otherwise, a reported value with nothing
  reproduced under its name, an assumption no target relies on, a revision or dissent missing from
  `interventions`.

## What only you can check

Each item has its id in `audit/pre-seal.yaml`.

### The facts against the evidence

- [ ] `reported-as-printed`: Each `reported` value is what the paper prints, at its precision, from the
      place `where` names. Look it up again in `audit/source/`.
- [ ] `outcomes-follow-rubric`: Each outcome is the one the rubric gives for these values and this
      tolerance: `consistent` and not `close` when the numbers are outside the tolerance, `inconsistent`
      only when the conclusion itself changes. A figure's outcome rests on the numbers behind it, never on
      its look.
- [ ] `targets-complete`: The targets are still the ones the paper's conclusions rest on: nothing was
      dropped quietly because it was hard. What was left out is `skipped` or `blocked`, with why.
- [ ] `key-is-abstract`: `key` marks what backs the abstract, not what reproduced well.
- [ ] `facts-as-happened`: `availability`, each artefact's `access` and `license`, and each target's
      `starting_point`, `method_source`, `compute` and `limited_by` say what actually happened.

### The findings

- [ ] `finding-paper-faithful`: `finding.paper` is what the paper says, quoted or closely paraphrased, not a
      version that is easier to contradict.
- [ ] `finding-audit-numbers`: `finding.audit` states what you found with the numbers that show it.
- [ ] `finding-why-supported`: `finding.why` is supported by something a reader can check: an alternative
      you ran (in `alternatives_tried`, with its result), a passage of the paper, a count in the deposited
      data. Where you could not tell, it says so and the cause is `unknown`.
- [ ] `finding-cause`: `cause` is the most likely one, and `not-reproduced` only when the method as
      described, on the published data, gives another result and nothing else explains it.

### The report against the facts

- [ ] `summary-matches`: The summary says what the scorecard and the findings say: the same counts, the same
      key results, no softer and no harder. Read the headline, then the summary, and ask whether one person
      wrote both.
- [ ] `numbers-match`: Every number you typed into a section (text, captions, your own tables and figures)
      equals the value in `targets.yaml` or in the result file. Prefer reading them from the files in the
      report script.
- [ ] `sections-show-comparison`: Each section of a result that differs shows the comparison itself: the
      paper's values, yours, the one figure or table that shows the difference, and the evidence for why. It
      names its assumptions by id.
- [ ] `scope-sections-match`: "Scope and resources" matches `depth`, each `limited_by` and the recorded
      resources. "Not attempted" lists every blocked and skipped result with what would unblock it.
      "Assumptions", "Gaps and openness" and "Effort" match `paper.yaml`.
- [ ] `no-overclaim`: Nothing in the report claims more than was done: a result audited from the authors'
      tables is not described as reproduced from raw data.
- [ ] `rerun-command`: "How to rerun" gives the command that works on the packed archive.

### The pipeline

- [ ] `config-sources-real`: Each comment in `config.yaml` names a real source: the section is in the paper,
      the file and line are in the authors' code at the pinned commit, the assumption id is declared. A
      comment that only describes the parameter is not a source.
- [ ] `no-paper-inputs`: No reported value, cluster label or figure coordinate of the paper is an input
      anywhere (rule 3), and nothing was tuned towards the paper after comparing (rule 4): the declared
      choice is still the result, the alternatives are recorded.
- [ ] `archive-tested`: `codeflower-repro test` passed on the archive that `archive:` points at, after the
      last change.
- [ ] `archive-contents`: The archive holds no dataset whose licence forbids redistribution, no copy of the
      authors' code unless its licence allows it, and nothing from `audit/source/`.

### Fairness, licences and what becomes public

- [ ] `fair-wording`: Every finding and section describes what differs and what was missing, never intent.
      Read them as the paper's authors would.
- [ ] `paper-figures-licence`: The report holds none of the paper's own figures or tables unless the paper
      is CC-BY or CC0, and then credits them.
- [ ] `plan-agrees`: The plan in Roots is redrawn (`add_plan`) and its conclusions agree with the outcomes.
- [ ] `user-knows-public`: The user knows the folder, the transcript of this chat and the plan with their
      comments will be public, and has had the chance to object.
