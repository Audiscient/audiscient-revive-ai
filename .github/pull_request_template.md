## What changes for a user?

## How to reproduce with synthetic data

## Evidence for changes to file handling

Describe the expected result before running the tests. Include a valid or unfamiliar example that should stay untouched and a known defect. List any records omitted from the proposed copy and explain why.

## Checks

- [ ] I ran `python tools/recovery_evidence.py` for recovery or sharing changes and reported any missed, skipped or unexpected outcomes.
- [ ] I included the Windows version, architecture and pass, fail and skip totals.
- [ ] I checked the original hashes and the effect of declining the operation.
- [ ] I tested a late edit and a prior good backup for any write path I changed.
- [ ] I kept real profiles, messages, credentials, logs and screenshots of private material out of this change.
