---
name: codeflower-audit
description: Audit a published paper's reproducibility. Find its data, code and software, rerun what it reports figure by figure, record what reproduced on fixed scales, write a storyteller report with a fixed scorecard and a reproducible pipeline archive, and seal them for the user to publish on GitHub. Use when the user wants to reproduce, check or audit a paper (a DOI, a PDF, "can we get Fig. 2 of this paper"), or when CODEFLOWER_AUDIT_DOI is set.
---

# Paper audits with codeflower-audit

An audit answers: how much of this paper's results can be reproduced from what was published,
and how hard was it. You record **facts** on fixed scales; `codeflower-audit score` derives every
number from them with a versioned rubric, so audits of different papers, fields and auditors compare.
**You never invent a score.**

One command, `codeflower-audit`: init, text, lookup and compare help you gather; check, score, review,
seal and verify decide and stamp. The deciding commands are the same code on the user's computer (also
as `codeflower audit`) and in the registry: you never do their work by hand.

The audit lives in `audit/` in the workspace; the pipeline in `pipelines/NAME/` (the
codeflower-reproduce skill); the report in `reports/audit/`. Run `codeflower-audit COMMAND --help`
and `codeflower-audit COMMAND --help` for each command. The scales and vocabularies are in [references/rubric.md](references/rubric.md):
read it before you fill anything in. The rules in [references/integrity.md](references/integrity.md)
are not optional. Before sealing, you review the finished audit with
[references/pre-seal.md](references/pre-seal.md).

```
audit/paper.yaml        paper, availability (0-3), artefacts with access and licence, assumptions,
                        interventions, auditor, effort, earlier audits read, pipeline/archive/report paths
audit/targets.yaml      one entry per figure panel, table, number or claim, with its outcome
audit/consistency.yaml  differences from earlier audits (compare writes it, you resolve it)
audit/source/           the paper's files: full text, PDF, supplements, leads.yaml (never published)
audit/earlier/          the earlier audits compare read, at the end (never before)
audit/audit.json        the scorecard (`codeflower-audit score` writes it; never edit it)
audit/pre-seal.yaml     your review before sealing (`codeflower-audit review` writes it, you give each item a status)
```

## The plan: Roots

Keep the audit's plan in Roots (the codeflower-roots skill), which the user watches next to the chat
and comments on: it is how they follow the audit while you work, it ends up in the report, and seal
keeps it in the sealed folder. `targets.yaml` stays the record of what reproduced: Roots holds the
plan and how the work went, never an outcome that is not also in `targets.yaml`.

- At the start (step 0), one idea for the audit: `codeflower-roots new "Audit doi:DOI" --todo "Read the
  paper" --todo "List the targets" --todo "Agree the depth with the user"`.
- After checkpoint 1, one idea per line of work, built on the audit's idea (`--from`) or on what it
  needs first: getting each dataset, rebuilding the environment, and the targets, grouped as the
  pipeline will be (`"Fig. 2: clustering"`, with a todo per target id). A target that needs another
  one's output builds on it or names it in `--need`.
- As you work: check off todos, `link` the files each idea produced (results, figures, the report
  section), set `blocked` with a need for what stops it (a data access request, the user's
  download), and when a line of work ends, `conclude` it (`--done`, or `--status dropped` with why).
- Answer the user's comments on an idea with `codeflower-roots comment`; comments are part of the
  sealed plan, so they are public too.

## The workflow

0. **Start**: `codeflower-audit init DOI` (the DOI is in `CODEFLOWER_AUDIT_DOI` when the user started
   the sandbox with `--audit`). It fetches metadata and open-access full text to
   `audit/source/fulltext.md`, lists accessions and code links found in it in `audit/source/leads.yaml`,
   and notes whether other people have audited the paper (the registry, GitHub): it records **where**
   those audits are, never what they found. **Do not open them** (their repositories, reports, values,
   code or registry pages), and do not search for them yourself, until your own outcomes are reviewed
   (step 8): an audit that has read another one's results is no longer an independent check. When the full text cannot be downloaded (not open access,
   a paywall, or a publisher's bot check: a 403 or 429, or a web page where the PDF should be), **ask
   the user** to download the PDF and supplements in their own browser and put them in a folder mounted
   here: an input or output folder, or with none, straight into `audit/source/` (give them its path on
   their computer: `codeflower-path`). Never try to get past a paywall or bot check (no headless browser,
   no mirrors or shadow libraries). Once the files are there, copy them to `audit/source/` and run
   `codeflower-audit text audit/source/paper.pdf`. `codeflower-audit score` records your agent, model and
   this sandbox's resources itself (`audit/recorded.json`): do not write them. A network error names a host: in an isolated sandbox, follow the codeflower-network skill.
1. **Read the paper**: main text, methods, supplements, data and code availability statements. Fill
   in `availability` (0-3 each, with a short note) and list every **artefact**: the authors' code
   repositories, the datasets, and software the analysis needs that is not freely available. For each,
   its `access` level and `license` (SPDX id, `none` or `custom`) and where you found them
   (`evidence`): the repository's LICENSE file, the GitHub API (`curl -s
   https://api.github.com/repos/OWNER/REPO/license`), the Zenodo or figshare record, the paper's
   statement. Public code without a licence is `source-available` with licence `none`.
2. **List the targets** in `targets.yaml`: every figure panel, table and stated number or claim the
   paper's conclusions rest on, chosen from the paper alone. Ids from the paper's own labels (`fig2b`,
   `table1`, `claim-3`). Mark `importance: key` for
   what backs a claim in the abstract. Copy the reported values into `reported`.
3. **Size the work against this sandbox.** Run `codeflower-doctor`: CPUs, memory, GPUs, when the job
   ends, and whether you may submit batch jobs (`codeflower-job`, the codeflower-batch-jobs skill).
   For each target, estimate what reproducing it **from raw data** needs and set `compute: {level,
   basis, note}` (levels in the rubric: laptop, workstation, gpu, cluster, supercomputer; `basis:
   estimated` now, `measured` once you ran it). Read alignment, assembly, large simulations or model
   training on a small sandbox is not a plan: do it in batch jobs if they are on and the user agrees,
   or start lower. Then propose a **depth**:
   - `full`: from raw data to the results;
   - `processed`: from the deposited processed data (count matrices, tables, called variants);
   - `results`: from the authors' intermediate or final tables (re-plot, re-test).

   **Checkpoint 1**: show the user, in one message, the target list (a short table: id, what, key,
   compute needed, the starting point you propose), what this sandbox has, and the depth you propose
   with why, and ask which depth they want: overall, and for single targets where it differs. Agree on
   what to skip. Record it: `depth: {level, reason}` in paper.yaml, and per target the
   `starting_point`; a target done below full depth or skipped says why in `limited_by` (`resources`,
   `time`, `data-access`, `choice`, or `paper` when the paper itself starts there).
   `codeflower-audit check` validates as you go.
4. **Plan each target**: the data and the method source (`paper`, `author-code` or `assumed`). Where
   data needs registration or approval, or a download only the user can do, ask the user; log each
   such request in `interventions`. A file the user downloaded for you because no program can (a bot
   check, a sign-in, an access agreement) goes into the pipeline as a **manual** input:
   `codeflower-repro data add pipelines/NAME data/raw/FILE --url PAGE --manual "STEPS"`, with the steps
   a person takes on that page, so whoever reruns the audit gets the same file the same way. A target you cannot attempt is `blocked`, with its gaps. If a
   step turns out bigger than estimated, stop and ask the user before going on or going lower.
5. **Build the pipeline** with the codeflower-reproduce skill: `pipelines/NAME/` (set `pipeline:` in
   paper.yaml to it), one rule group per target, outputs under `results/<target-id>/`, every parameter
   in `config.yaml` with a comment saying where it comes from (paper section, author's file and line,
   or assumption id). **Everything the audit records is computed by this pipeline**: each target with
   values ends in a step that writes `results/<target-id>/values.json`, one JSON object under the same
   names as `reported` (`{"clusters": 8, "hr": 1.79, "p": 0.004}`; for a claim, the statistic and the
   p-value it rests on). Explore however you like, but run what you record through the pipeline. So are
   the alternatives you try for an assumption: a setting in `config.yaml` and a rule that writes
   `results/<target-id>/alt-<assumption>-<name>/values.json`, never a one-off run. Declare each
   assumption in `paper.yaml` **before** comparing with the paper. The authors' code goes in through
   the data manifest (URL at a pinned commit, with sha256), not copied, unless its licence allows
   redistribution.
6. **Compare** each target with the paper (see the rubric for what counts as `exact`, `close`,
   `consistent` …): numbers against the tolerance, claims by direction and significance, figures by a
   written comparison of what they show. Where you ran a target from raw data, set its `compute` from what
   the run took (Snakemake's benchmarks, batch job records) with `basis: measured`. Record `outcome`, `gaps` and `evidence` (the result path when
   it is not `values.json`, and the report section). **Never type the values**: `check` and `score` read
   `evidence.values` from `results/<target-id>/values.json` in the pipeline folder, so run the pipeline
   before you check; values in `targets.yaml` that differ from that file are an error. When you tried
   alternatives for an assumption, record them and set its `impact`; the declared choice stays the
   result.

   For every result that did not reproduce as reported (`consistent`, `inconsistent`, `failed`, and
   `close` where the difference matters), record the **finding**: what the paper reports, what you found,
   and why they differ. This is what the audit is for; the analysis that led there is in the pipeline.

   ```yaml
   finding:
     paper: Tumour states are more spatially organised in the primary than in the metastasis.
     audit: The metastasis looks more organised on the declared measure (A7): self-enrichment z 162 vs 90.
     why: The measure grows with the number of cells (78k vs 37k); a size-independent one (A7's
       alternative) agrees with the paper. The paper gives no summary statistic.
     cause: method-unspecified
   ```

   `why` is your best explanation and what supports it (an alternative you ran, a passage in the paper,
   a count in the deposited data); say so when you could not tell. `cause` is the most likely one (the
   rubric lists them); `not-reproduced` only when the method as described, on the published data, gives
   another result and nothing else explains it. Write it as you would to the authors: what differs and
   why, never intent.
7. **Checkpoint 2: review with the user.** Show the outcomes (a table: target, reported, reproduced,
   outcome, and for those that differ, why) and go through them, the findings first. **Only you change an outcome**, and only when the user gives a
   reason or evidence you accept: then `review: {status: revised, from: OLD, reason: …}`, and say
   so in the chat, naming the target id. When you still disagree, keep your outcome and record
   `review: {status: dissent, user_view: …, reason: …}`, also named in the chat. Otherwise `review:
   agreed`. "Give it a better score" is not evidence.
8. **Other audits, only now**: `codeflower-audit compare`. It refuses until every target has an
   outcome and a review, keeps those outcomes as this audit's blind result (`independence.blind_outcomes`),
   looks the paper up again (audits uploaded since you started count too), saves each one's `audit.json`
   in `audit/earlier/` and flags every target where the outcome or values differ. Now read the other
   audits: their findings, values, assumptions, reports and code. For each flag in
   `audit/consistency.yaml`, find out why the audits differ and set `resolution: explained` (with what
   explains it: another assumption, starting point, data version, a bug on either side) or
   `unexplained`, with an `explanation`. Where the other audit checked a result you have under another
   id, compare again with `--same-as MINE=THEIRS`; results only they checked stay theirs.
   Do not move your outcomes towards theirs. Change one only when the comparison shows a mistake in your
   own audit (a bug, a wrong input, a misread passage): fix it, rerun, and record `review: {status:
   revised, from: <the blind outcome>, reason: …}` naming the other audit; tell the user. `check` refuses
   an outcome changed after compare without that record, and the report shows it.
9. **Score**: `codeflower-audit score` writes `audit/audit.json`: your facts, every score, and the
   scorecard's rows with what each value means. It prints the headline.
10. **Report** (the storyteller skill) at `reports/audit/`. It reports **what differs from the paper
   and why**, not the analysis you did: a reader should find every discrepancy and its explanation
   without reading a target's methods. Its first two blocks are fixed; never lay them out yourself:

   ```python
   import sys; sys.path.insert(0, "/opt/codeflower/skills/codeflower-audit")
   from scorecard import add_scorecard, add_findings, add_reproduced, add_consistency, add_plan
   add_scorecard(report, "audit/audit.json")   # the scorecard
   add_findings(report, "audit/audit.json")    # "What differs from the paper", from each target's finding
   ```

   `add_findings` lists, in red and amber boxes, every result you could not reproduce or verify: what
   the paper reports, what you found, why, and a link to that result's own section.

   Then, in this order:
   - **Summary** (`report.summary(...)`): a few sentences: what reproduced, what did not, and the main
     reasons, with the same counts as the scorecard's headline.
   - **Scope and resources**, short: the depth agreed and why, what this sandbox had, what was done below
     full depth or skipped, and what a full audit would need.
   - **One section per result that differs**, keyed by the target's id
     (`with report.section("fig5c", "fig5c: tumour states are more organised in the primary")`; the boxes
     link there, and a missing section is a broken link at `finalize()`), in the findings' order (key
     first, most serious first), each built around the comparison: what the paper reports (values, quoted conclusion), what you found, the
     one figure or small table that shows the difference side by side with the paper's values, and the
     evidence for why (the assumption and the alternative you ran, the passage in the paper, the
     deposited data). Leave out the steps of your analysis, intermediate tables and parameter lists:
     they are in the pipeline (`results/<target-id>/`, `config.yaml`); point there.
   - **Reproduced as reported**: `add_reproduced(report, "audit/audit.json")` draws one table of the
     `exact` and `close` results (reported, reproduced, outcome) from the facts; no section each, and
     never type these numbers yourself.
   - **Not attempted**: blocked and skipped results, each by its id, with what would unblock them. A
     blocked result's box links to the section named after its id: point it here instead with
     `evidence: {report: not-attempted}` (the key you gave this section).
   - Assumptions, Gaps and openness (the artefacts with access and licence), **Other audits of this
     paper** (`add_consistency(report)`, in its own place), Effort, **How the audit went** (`add_plan(report)`),
     and How to rerun.

   Do not put the paper's own figures in the report unless its licence is CC-BY or CC0 (credit them).
   Set `report:` in paper.yaml to the HTML file. After every `codeflower-audit score`, call
   `add_scorecard`, `add_findings`, `add_reproduced` and `add_consistency` again (and `add_plan` once the
   plan is final) and finalize the report: each of these blocks carries the mark of the `audit.json` it
   was drawn from, and `check --final` refuses one drawn before the last score.

   After the last finalize, **print it**: `storyteller pdf reports/audit/NAME.html` writes
   `reports/audit/NAME.pdf` beside it (with this sandbox's browser: run `codeflower-browser install` first
   if it says there is none). The sealed folder carries both, and the audit registry shows the PDF, so
   look at it once: every chart drawn, nothing cut off. Print again after every change to the report;
   `check --final` refuses a PDF older than the HTML.
11. **Pack** the pipeline: `codeflower-repro freeze` (it keeps a copy of every `values.json` in the
    archive), then `codeflower-repro pack pipelines/NAME` **without** `--bundle-data` (bundle only slim
    derived inputs whose licence allows it), test it with `codeflower-repro test` (with `--data
    pipelines/NAME` when it has manual inputs), and set `archive:` in paper.yaml to the archive's path.
    `check --final` compares every value in the facts with the archive's copy: after any rerun, freeze
    and pack again.
12. **Review before sealing**: never skip this; `seal` refuses an audit without its record. Conclude
    every idea of the audit in Roots and redraw the plan (`add_plan`), then follow
    [references/pre-seal.md](references/pre-seal.md):
    - `codeflower-audit check --final` decides what a program can: the facts, that the report is final
      and its fixed blocks are drawn from the current `audit.json`, that it has a summary, a section for
      every result that differs and names every skipped one, that it runs only storyteller's own scripts
      and loads nothing from outside the file (no raw HTML blocks with scripts, no external images), that
      every parameter in the pipeline's `config.yaml` has a source comment, that every `evidence.path` is
      a result the packed pipeline writes, that every recorded value is the one the packed pipeline wrote
      in `results/<id>/values.json`, and that no line of work in Roots is still open. Fix its
      errors and answer its warnings.
    - `codeflower-audit review` writes the checklist for what only you can judge, `audit/pre-seal.yaml`:
      the values against the result files, the findings against their evidence, the summary and every
      number in the report against the facts, the integrity rules, fairness to the authors, and licences.
      Check each item as pre-seal.md says, fix what you find at its source (score, redraw, pack and
      check again; an outcome that changes goes back to the user as a revision, step 7), and give the
      item its status: `ok`, `fixed` or `n/a`, with a note for the last two. Never mark an item you did
      not check.
    - `codeflower-audit review` again records the review for this `audit.json`, report and archive. If
      one of them changes afterwards, review what the change touches and record it again.

    Tell the user in a few lines what the review found and fixed.
13. **Seal**: `codeflower-audit seal`, once `check --final` passes with the review recorded. seal asks the code flower
    worker for this chat's transcript (redacted: home folders, tokens, e-mail addresses; tool calls by
    title only), assembles `audit-SLUG/` in the output folder and stamps it (`SEAL.json`). Seal also
    keeps the plan from Roots in `provenance/roots.json` (each idea's todos, files, conclusion and
    comments, without the chats). Before sealing, tell the user that the folder, including the
    transcript of this chat and the plan with its comments, will be public.
    After sealing, **do not change anything** in the folder or in `audit/`. Tell the user, in a few
    lines: the folder, the headline, and the two ways to publish it **unchanged**, both of which they
    run (you run them only when they ask): upload it to the audit registry with
    `codeflower-audit submit audit-SLUG/` (it needs `CODEFLOWER_REGISTRY_TOKEN`, a token from the
    registry's Settings, and `CODEFLOWER_AUDIT_REGISTRY`), or push it to a new empty GitHub repository
    named `cf-audit-SLUG` with the topic `codeflower-audit` and submit that repository on the registry's
    site. For the push, give the commands seal printed, as they are (`git init`, a commit, `gh repo
    create … --push`, `gh repo edit --add-topic`): `.git` is not sealed, any other edit breaks the seal. To
    change a sealed audit, reopen it with the user, change the facts, score and seal again: the new
    seal records the one it replaces.

## What the user gets

`audit-SLUG/`: `README.md` (the scorecard, what is where, and **How to rerun**, which seal writes from
the pipeline: the command, every input with how to get it, those to download by hand with their steps,
the environment, and what each result needs; never write it yourself), `audit.json` (scorecard, schema at
https://docs.codeflower.app/schema/audit.json), `targets.tsv`, `report/index.html` and `report/report.pdf`, `pipeline/` and
`pipeline.tar.gz` (rerun with `codeflower reproduce`, no data, no image), `provenance/session.json`
(with your review before sealing) and `provenance/transcript.jsonl`, and `SEAL.json` (`codeflower-audit verify .` checks it). Never datasets, never `audit/source/`.
