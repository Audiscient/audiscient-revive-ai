# Contributing

Start with a synthetic example that reproduces one behavior. Include the expected outcome, actual outcome, Windows architecture and the smallest non-private steps to repeat the check.

For a parser change, provide one healthy example, one confirmed format error and one unfamiliar layout. For a change involving backup or restore, compare hashes before and after, test a late edit and check that a declined action leaves the original untouched.

Run [the synthetic recovery checks](docs/evidence.md) and `Verify-Demo.cmd`, then build with `Build-Windows.cmd` and run `python tools/check_windows.py` on Windows. Report skipped tests and failures. Keep test expectations independent of the output under test. Do not weaken a safety check to make an older example pass.

Use [the security guide](SECURITY.md) for sensitive reports. Never attach private chat exports, account files, credentials or personal data.

## What belongs in Git

Commit source, build scripts, documentation, notices and synthetic tests. Keep real profiles, exported conversations, recovery folders, diagnostics, credentials, installers and release archives outside the checkout. The ignore rules cover common names, but they cannot recognize private content or protect a tracked file that was overwritten.

Before committing, check `git status --short` and `git diff --cached`. For a new demo, generate it from scratch, review the contents, add its exact path to `.gitignore` and record its SHA-256 in `tools/fixtures.json`. Avoid broad folder exceptions and forced adds.
