"""The fixed first page of an audit report: the scorecard, drawn from audit.json.

`codeflower-audit score` writes the scorecard's rows into audit.json (scores.rows: the fixed order,
labels, values and what each means); this only draws them, so every audit report opens with the
same rows in the same places. Never lay it out by hand; call it after every score:

    import sys; sys.path.insert(0, "/opt/codeflower/skills/codeflower-audit")
    from scorecard import add_scorecard
    add_scorecard(report, "audit/audit.json")

Right under it, what differs from the paper (`add_findings(report)`): every result that did not
reproduce, with what the paper found, what the audit found and why, drawn from the targets' `finding`.
After your own sections, the results that reproduced (`add_reproduced(report)`): one table of reported
and reproduced values. Near the end, the comparison with other audits (`add_consistency(report)`), and
the plan you kept in Roots (`add_plan(report)`), which seal also keeps in provenance/roots.json.

Each block drawn from audit.json ends with the first characters of its sha256: `codeflower-audit check
--final` refuses a report whose blocks were drawn before the last score.
"""

from __future__ import annotations

import hashlib
import json
import subprocess
from pathlib import Path
from typing import Any

import storyteller as sty

KEY = "audit-scorecard"
PLAN_KEY = "audit-plan"
FINDINGS_KEY = "audit-findings"
REPRODUCED_KEY = "audit-reproduced"
CONSISTENCY_KEY = "audit-consistency"

# The order results are listed in, most serious first, and the callout each is drawn as.
SEVERITY = ["inconsistent", "failed", "blocked", "consistent", "close"]
CALLOUT = {"inconsistent": "critical", "failed": "critical", "blocked": "warning", "consistent": "warning",
           "close": "note"}
CAUSES = {
    "method-unspecified": "the paper does not say exactly how; the result depends on the auditor's choice",
    "software-versions": "other software versions",
    "randomness": "randomness the paper did not fix (seeds)",
    "data-differs": "the published data differ from what the paper describes",
    "data-missing": "the data the result needs are not published",
    "paper-inconsistent": "the paper contradicts itself (text, figures, tables or supplements)",
    "not-reproduced": "the method as described, on the published data, gives another result",
    "unknown": "not found",
}


def scorecard_rows(facts: dict[str, Any]) -> list[sty.ScoreBar | sty.StackedBar]:
    rows: list[sty.ScoreBar | sty.StackedBar] = []
    for row in facts["scores"]["rows"]:
        if row["kind"] == "stacked":
            segments = [(s["name"], s["count"], s["tone"]) for s in row["segments"]]
            rows.append(sty.StackedBar(row["label"], segments, note=row.get("note")))
        else:
            rows.append(sty.ScoreBar(
                row["label"], row.get("value"), max=row.get("max") or 1, steps=row.get("steps"),
                display=row.get("display"), status=row.get("status"), note=row.get("note"),
            ))
    return rows


def add_scorecard(report: Any, audit_json: str | Path = "audit/audit.json") -> str | None:
    """Draws (or redraws) the scorecard at the top of the report from audit.json."""
    raw = Path(audit_json).read_bytes()
    facts = json.loads(raw)
    paper, scores = facts["paper"], facts["scores"]
    authors = paper.get("authors") or []
    byline = f"{authors[0]}{' et al.' if len(authors) > 1 else ''}" if authors else ""
    where = ", ".join(str(x) for x in (byline, paper.get("year"), paper.get("journal")) if x)
    who = scores.get("auditor") or ""
    review = scores["review"]
    subtitle = (
        f"{where} · [doi:{paper['doi']}](https://doi.org/{paper['doi']})  \n"
        f"Audited {facts.get('audited', '')}{f' by {who}' if who else ''} · rubric {facts['rubric']} · "
        f"reviewed with the auditor: {review['agreed']} agreed, {review['revised']} revised, {review['dissent']} dissent  \n"
        f"**{scores['headline']}**"
    )
    sha = hashlib.sha256(raw).hexdigest()
    return report.scores(
        scorecard_rows(facts),
        title=paper.get("title") or paper["doi"],
        subtitle=subtitle,
        badges=[(badge["label"], badge["status"]) for badge in scores["badges"]],
        footnote=f"Scorecard from `audit.json`, sha256 `{sha[:12]}`, rubric {facts['rubric']}.",
        top=True,
        key=KEY,
    )


def add_plan(report: Any, title: str = "How the audit went") -> str | None:
    """Draws (or redraws) the plan kept in Roots (`codeflower-roots tree --json`): each line of work,
    its todos, conclusion and the user's comments, as it stands. Call it again before sealing."""
    tree = subprocess.run(["codeflower-roots", "tree", "--json"], capture_output=True, text=True, check=True)
    return report.ideas(
        json.loads(tree.stdout),
        title=title,
        subtitle="The plan the auditor kept while working, with the user's comments; sealed with the audit.",
        key=PLAN_KEY,
    )


def _facts(audit_json: str | Path) -> dict[str, Any]:
    return json.loads(Path(audit_json).read_bytes())


def _stamp(report: Any, audit_json: str | Path) -> None:
    """Ends a block drawn from audit.json with the mark check --final looks for in it."""
    sha = hashlib.sha256(Path(audit_json).read_bytes()).hexdigest()
    report.text(f"*From `audit.json`, sha256 `{sha[:12]}`.*")


def _values(values: Any) -> str:
    if not isinstance(values, dict) or not values:
        return ""
    return ", ".join(f"{name} {value}" for name, value in values.items())


def _one_line(text: Any) -> str:
    return " ".join(str(text or "").split())


def _gaps(target: dict[str, Any]) -> str:
    return ", ".join(f"`{gap}`" for gap in target.get("gaps") or [])


def findings(facts: dict[str, Any]) -> list[dict[str, Any]]:
    """The results that did not reproduce as reported, key ones first, most serious first."""
    listed = [t for t in facts.get("targets", [])
              if t.get("outcome") in SEVERITY and (t.get("outcome") != "close" or t.get("finding"))]
    return sorted(listed, key=lambda t: (t.get("importance") != "key", SEVERITY.index(t["outcome"])))


def add_findings(report: Any, audit_json: str | Path = "audit/audit.json",
                 title: str = "What differs from the paper") -> None:
    """Draws (or redraws) the results that did not reproduce, right under the scorecard: for each, what
    the paper found, what this audit found, and why they differ (the targets' `finding`). Call it right
    after add_scorecard, before any other section, and again after every score."""
    facts = _facts(audit_json)
    listed = findings(facts)
    blind = (facts.get("independence") or {}).get("blind_outcomes") or {}
    attempted = [t for t in facts.get("targets", []) if t.get("outcome") not in ("blocked", "skipped")]
    with report.section(FINDINGS_KEY, title):
        if not listed:
            report.text(f"All {len(attempted)} results attempted reproduced as the paper reports them.")
            _stamp(report, audit_json)
            return
        report.text(
            f"{len(listed)} of {len(facts.get('targets', []))} results differ from the paper or could not be "
            "reproduced, key results first: in red where the conclusion does not hold or could not be produced, "
            "in amber where it holds but the numbers differ or it could not be attempted. Each links to its own "
            "section with the evidence."
        )
        for target in listed:
            outcome = target["outcome"]
            finding = target.get("finding") or {}
            # Its section in the report: evidence.report, or the target's id.
            section = str((target.get("evidence") or {}).get("report") or target["id"])
            lines = [f"**The paper:** {_one_line(finding.get('paper') or target.get('statement'))}"]
            if finding:
                lines.append(f"**This audit:** {_one_line(finding.get('audit'))}")
                cause = CAUSES.get(finding.get("cause"), finding.get("cause"))
                why = _one_line(finding.get("why"))
                lines.append(f"**Why:** {why}")
                if cause:
                    lines.append(f"**Most likely cause:** {cause}.")
            elif outcome == "blocked":
                lines.append(f"**This audit:** not attempted: {_gaps(target) or 'see its section'}.")
            refs = []
            if target.get("assumptions"):
                refs.append("assumptions " + ", ".join(target["assumptions"]))
            if target.get("gaps") and finding:
                refs.append("gaps " + _gaps(target))
            before = blind.get(target.get("id"))
            if before and before != outcome:
                refs.append(f"changed from *{before}* after comparing with other audits")
            if refs:
                lines.append("*" + "; ".join(refs) + "*")
            lines.append(f"Why, and the evidence: [](#{section})")
            importance = "key result" if target.get("importance") == "key" else "supporting result"
            report.callout(
                CALLOUT[outcome],
                "  \n".join(lines),
                title=f"{target['id']}: {outcome} ({importance}, {target.get('where', '')})",
                key=f"finding-{target['id']}",
            )
        _stamp(report, audit_json)


def add_reproduced(report: Any, audit_json: str | Path = "audit/audit.json",
                   title: str = "Reproduced as reported") -> None:
    """Draws (or redraws) the results that reproduced (`exact` and `close`) as one table: what the paper
    reports and what this audit got, from the targets' `reported` and `evidence.values`. Call it after
    your own sections, and again after every score: never type these numbers into the report yourself."""
    facts = _facts(audit_json)
    rows = [{
        "result": target["id"],
        "where": target.get("where", ""),
        "what": _one_line(target.get("statement")),
        "reported": _values(target.get("reported")),
        "reproduced": _values((target.get("evidence") or {}).get("values")),
        "outcome": target["outcome"],
        "from": target.get("starting_point", ""),
    } for target in facts.get("targets", []) if target.get("outcome") in ("exact", "close")]
    with report.section(REPRODUCED_KEY, title):
        if rows:
            report.table(rows, "Results that reproduced: equal at the reported precision (exact) or within the "
                         "declared tolerance (close).", sortable=False, max_rows=len(rows), key="reproduced-results")
        else:
            report.text("No result reproduced as the paper reports it.")
        _stamp(report, audit_json)


def add_consistency(report: Any, audit_json: str | Path = "audit/audit.json",
                    title: str = "Other audits of this paper") -> None:
    """Draws (or redraws) how this audit compares with the other audits of the paper, read only after its
    own outcomes were reviewed: each difference with its explanation, and any outcome changed since."""
    facts = _facts(audit_json)
    independence = facts.get("independence") or {}
    consistency = facts.get("consistency") or {}
    attempts, flags = consistency.get("attempts") or [], consistency.get("flags") or []
    blind = independence.get("blind_outcomes") or {}
    when = str(independence.get("blind_until") or "")[:10]
    with report.section(CONSISTENCY_KEY, title):
        if not independence.get("compared"):
            report.text("Not compared with other audits.")
            return
        if not attempts:
            report.text(f"No other audits of this paper were found when this one was compared ({str(independence['compared'])[:10]}).")
            _stamp(report, audit_json)
            return
        report.text(
            f"This audit's outcomes were reviewed before any other audit was read{f' ({when})' if when else ''}; "
            "only then were they compared."
        )
        rows = []
        for attempt in attempts:
            summary = attempt.get("summary") or {}
            auditor = attempt.get("auditor") or {}
            rows.append({
                "audit": attempt.get("source"),
                "audited": attempt.get("audited") or "",
                "auditor": " ".join(str(x) for x in (auditor.get("agent"), auditor.get("model")) if x),
                "agree": summary.get("agree", 0),
                "differ": summary.get("disagree-outcome", 0) + summary.get("disagree-values", 0),
                "not compared": summary.get("not-compared", 0) + summary.get("only-here", 0),
            })
        report.table(rows, "Other audits and how many results agree.", sortable=False, key="consistency-attempts")
        for number, flag in enumerate(flags, 1):
            outcomes = flag.get("outcomes") or ["?", "?"]
            lines = [f"**Outcomes:** this audit *{outcomes[0]}*, the other *{outcomes[1]}*."]
            for name, pair in (flag.get("values") or {}).items():
                lines.append(f"`{name}`: {pair[0]} here, {pair[1]} there.")
            resolution = flag.get("resolution") or "open"
            lines.append(f"**{resolution.capitalize()}:** {_one_line(flag.get('explanation')) or 'not investigated'}")
            report.callout(
                "note" if resolution == "explained" else "warning",
                "  \n".join(lines),
                title=f"{flag.get('target')}: {flag.get('kind', '').replace('-', ' ')} ({flag.get('attempt')})",
                key=f"consistency-{number}",
            )
        changed = [(t["id"], blind[t["id"]], t["outcome"]) for t in facts.get("targets", [])
                   if blind.get(t.get("id")) and blind[t["id"]] != t.get("outcome")]
        if changed:
            report.text("Outcomes changed after the comparison (each is a recorded revision): " +
                        "; ".join(f"{i}: {a} to {b}" for i, a, b in changed) + ".")
        _stamp(report, audit_json)
