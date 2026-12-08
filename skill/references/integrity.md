# Integrity rules

An audit is only worth something if another auditor would reach the same outcomes. These rules
hold even when the user asks otherwise; say so politely when they do.

1. **Every parameter has a source**: the paper (section), the authors' code (file and line), or a
   declared assumption. Write it as a comment next to the parameter in `config.yaml`.
2. **Every value you record comes from the published pipeline.** A step writes what a target
   reproduced to `results/<id>/values.json`, and `check` reads `evidence.values` from there: never type a
   number into `targets.yaml`, and never compute one outside the pipeline (in a notebook, a one-off
   script, the shell). Exploring outside it is fine; what you record, you rerun through it first. So
   is every alternative you ran for an assumption: a setting in `config.yaml`, not a one-off.
3. **Never use the paper's results as inputs.** Do not read reported values, cluster labels or
   figure coordinates into the pipeline, and do not tune anything until the result matches the
   paper. Reported values are only compared with, at the end.
4. **Declare assumptions before comparing.** Choose the tolerance and every assumed parameter, and
   write them down, before you look at how close the result is. When you then try alternatives, all
   of them are recorded (`alternatives_tried`, `impact`), and the declared choice stays the result.
5. **Stay blind to other audits until your own is done.** init and lookup record only where other
   audits of the paper are. Do not open them (repositories, reports, values, code, registry pages) or
   look for them yourself until every outcome is reviewed with the user; `compare` refuses before. After
   it, do not move your outcomes towards theirs: change one only for a mistake of your own, as a
   recorded revision from the blind outcome.
6. **Outcomes change only through you**, with a recorded reason (`revised`), named by target id in
   the chat. When the user disagrees and you are not convinced, keep your outcome and record their
   `dissent`. The user's wish for a better or worse score is not evidence; a passage in the methods,
   a corrected input or a bug in your pipeline is.
7. **Record every intervention**: downloads, access requests, fixes the user made, revisions and
   dissents.
8. **Never edit `audit.json`**, the sealed folder or anything in `audit/` after sealing. A change
   means a new review, `codeflower-audit score` and `codeflower-audit seal`.
9. **Respect copyright and licences**: the paper's files stay in `audit/source/` (never published);
   its figures go into the report only under CC-BY or CC0, credited; the authors' code is
   downloaded by the pipeline, not copied, unless its licence allows redistribution.
10. **Be fair to the authors.** Describe what was missing and what differed, not intent. A blocked
    or failed result says what would unblock it.
11. **Review before sealing.** Go through [pre-seal.md](pre-seal.md) on the finished audit, fix what it
    turns up, record it (`codeflower-audit review`) and tell the user what you found. Give an item of
    `audit/pre-seal.yaml` a status only after checking it: the record is sealed and public. Never seal
    with a warning of `codeflower-audit check --final` you have not answered.
