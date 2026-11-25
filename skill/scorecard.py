"""The fixed first page of an audit report: the scorecard, drawn from audit.json.

`codeflower-audit score` writes the scorecard's rows into audit.json (scores.rows: the fixed order,
labels, values and what each means); this only draws them, so every audit report opens with the
same rows in the same places. Never lay it out by hand; call it after every score:

    import sys; sys.path.insert(0, "/opt/codeflower/skills/codeflower-audit")
    from scorecard import add_scorecard
    add_scorecard(report, "audit/audit.json")

and, near the end, the plan you kept in Roots (`add_plan(report)`), which seal also keeps in
provenance/roots.json.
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
