# Audit: batch-b's CI change for v0.4.9 (#399)

Range 77974ed..f62a92c: how live-prepare finds Orbit's release files (#392),
the check that stops it on a build older than the pin, and the Orbit pin at
v0.3.13. About 1,000 inserted lines, most of them tests; no product code in
that range.

## Result

- Stages run: Function, Robustness, Safety, then Security. The older-build
  fix was written during the audit, reviewed inline by another agent, and
  audited again with the rest.
- No High or Medium findings. 5 Lows and 3 Notes.
- Fixed and reviewed: 1 Low.
- 4 Lows wait for after the release (#398).
- Security: no way in found.

After the audit, two small CI fixes were read by hand: one condition rewritten
in the form shellcheck asks for, and jq added to the fast job, with both
scripts made to refuse an empty answer on its older jq.

Then the Orbit pin moved to v0.3.15, and Update was taught two answers that
release can give (#400): about 50 lines of product code, the rest tests. Not
run through the stages again: one agent other than the author read every
changed product line against Orbit's contract and installer, trying to break
it, in two rounds. Its grades: 1 High, 2 Medium and 2 Low. The High was a
fault in a test, not in the launcher. Both Mediums were wording and are fixed,
1 Low is fixed, and 1 Low was refuted. The second round found nothing that
needed a change.

Audited-through: 702e8003a711874feee468866baf031024a3373f
