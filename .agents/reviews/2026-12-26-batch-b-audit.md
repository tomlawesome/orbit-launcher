# Audit: batch-b's CI change for v0.4.9 (#399)

Range 77974ed..f62a92c: how live-prepare finds Orbit's release files (#392),
the check that stops it on a build older than the pin, and the Orbit pin at
v0.3.13. About 1,000 inserted lines, most of them tests; no product code.

## Result

- Stages run: Function, Robustness, Safety, then Security. The older-build
  fix was written during the audit, reviewed inline by another agent, and
  audited again with the rest.
- No High or Medium findings. 5 Lows and 3 Notes.
- Fixed and reviewed: 1 Low.
- 4 Lows wait for after the release (#398).
- Security: no way in found.

After the audit, one condition was rewritten in the form shellcheck asks for,
with the same behaviour; that change was read by hand.

Audited-through: ce1765db9e5ee7a6359243aa77d6b0cc2f496c67
