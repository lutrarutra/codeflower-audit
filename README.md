# codeflower-audit

Paper audits for [code flower](https://docs.codeflower.app): how much of a published paper's results
reproduce, and how hard that was, recorded on fixed scales and sealed so anyone can check it.

An agent in a code flower sandbox does the audit with the `codeflower-audit` skill: it finds the
paper's data, code and software, reruns what the paper reports, and records **facts** (what was
available, what reproduced, what it took). It never writes a score. This repository holds
everything that turns those facts into a result, the same way wherever it runs:

| Command | What it does |
| --- | --- |
| `codeflower-audit check` | validates the facts against the rubric's vocabularies and rules; with `--final`, also that the report says what the facts say and the packed pipeline backs them |
| `codeflower-audit score` | derives every score with the rubric and writes `audit.json` |
| `codeflower-audit review` | starts and records the auditor's review before sealing (`pre-seal.yaml`), which `seal` requires |
| `codeflower-audit seal` | checks the deliverables, assembles the public folder and stamps it (`SEAL.json`) |
| `codeflower-audit verify` | checks a sealed folder: hashes, scores, report and transcript |
| `codeflower-audit submit` | verifies a sealed folder, then uploads it to the audit registry (`CODEFLOWER_AUDIT_REGISTRY`, with an API token in `CODEFLOWER_REGISTRY_TOKEN`) |

In the sandbox, `init`, `text`, `lookup` and `compare` gather the facts; they run
`gather/codeflower-audit-gather`, which needs Python and the network.

## Check a sealed audit

```sh
go install github.com/lutrarutra/codeflower-audit/cmd/codeflower-audit@latest
codeflower-audit verify audit-10-1234-example/
```

Or download the binary for your system from the [releases](https://github.com/lutrarutra/codeflower-audit/releases).
The code flower app has the same commands as `codeflower audit`.

## Formats

A sealed audit names the versions of the formats it uses: `audit.json` has `audit` and `rubric`,
`SEAL.json` has `seal`. The sandbox and the app pin releases of this module independently, so an
audit is often sealed by one release and verified by another: every release must verify the seals
of every earlier format version, and a change to a format raises its version.

- `audit.schema.json`: the schema of `audit.json` (published at https://docs.codeflower.app/schema/audit.json)
- `results/<id>/values.json` in the audit's pipeline: one JSON object of what a target reproduced, under the
  names of its `reported` values. `check` and `score` read `evidence.values` from it; codeflower-repro
  `freeze` keeps a copy in `expected/reference/`, which `check --final` (in the archive) and `verify`
  (from seal 3, in `pipeline/`) compare with `audit.json`
- `SEAL.json` versions: 2 adds `report/report.pdf`; 3 makes `pipeline/` the archive unpacked and every value
  one the pipeline wrote, both checked by `verify`, and adds How to rerun to the README
- `skill/references/rubric.md`: the scales and vocabularies, which `facts.go` and `rubric.go` apply
- `skill/references/pre-seal.md`: the auditor's review before sealing. `final.go` is the part of it a
  program decides; `review.go` has the checklist for the rest (the same items, which a test keeps the
  same) and records the answers in `pre-seal.yaml`, sealed as `pre_seal_review` in
  `provenance/session.json`. Both stop `check --final` and `seal` only: `verify` accepts every earlier
  seal as before
- `SEAL.json` `seal: 2` adds `report/report.pdf`, the report printed with `storyteller pdf` (the audit
  registry shows it, never the HTML). `verify` still accepts `seal: 1` folders, which have only
  `report/index.html`
- `provenance/roots.json` (optional, `roots_sha256` in `SEAL.json`): the plan the auditor kept in code
  flower's Roots, as `codeflower-audit seal` reads it from `codeflower-roots tree --json`, without the chats
- `storyteller_scripts.json`: the sha256 of every script storyteller inlines in reports, the only code
  an audit report may run (`make storyteller-scripts` adds a storyteller release's)

## Layout

```
*.go                    the audit package: facts, rubric, scores, report checks, seal and verify
cmd/codeflower-audit/   the command
internal/archive/       unpacks pipeline archives for the seal (the format is codeflower-repro's)
gather/                 the sandbox's gathering commands (Python)
skill/                  the codeflower-audit skill the sandbox installs for its agents
```

## Development

```sh
make test     # go vet and test, and the gatherer's tests (need uv, or CODEFLOWER_AUDIT_PYTHON with PyYAML)
make build    # build/codeflower-audit
```

Releases are `vX.Y.Z` tags on `main`; the release workflow publishes a binary per system.

## Licence

MIT
