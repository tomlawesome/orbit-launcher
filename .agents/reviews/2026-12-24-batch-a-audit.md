# Audit: batch-a for v0.4.9 (#397)

Range ec50dbf..bad14f2: the v0.4.9 work on batch-a, 13,410 inserted lines,
about 3,000 of them product code, plus the fixes the audit made.

## Result

- Stages run: docs pass, deleted-code and moved-code checks, Function,
  Robustness, Safety, then Security alone on the final head.
- No High findings. One Medium was refuted by the ruling. Of 13 Lows, the
  sweep flagged one to the ruling, which refuted it.
- Fixed and reviewed: 3 Lows and 1 docs finding. No fix was sent back.
- 9 Lows wait for after the release (#398). Notes are listed there too.
- Security: nothing beyond one Note, already covered.

After the audit, the Orbit pin moved to a commit with the same files; that
one-line change was read by hand.

Audited-through: 8124bf4489550ab36c10699a71aeb75522fefa88
