# Maintaining Audiscient Revive AI

Brandon Belong leads the project. This is a pre-release. There are no verified public usage figures yet.

## What matters for a release

- A healthy file or unfamiliar layout must not become an automatic repair candidate.
- A damaged or ambiguous source must not displace a validated backup.
- A proposed replacement must account for every omission and identify its untouched original.
- A changed target must stop automatic rollback. Interrupted writes need a restart test.
- All examples, reports and screenshots published here use fabricated data.

## Next checks

1. Test Windows on Arm on hardware. Exercise redirected Documents and removable storage.
2. Repeat the [native Windows checks](native-review.md) whenever a message structure or provider changes.
3. Collect synthetic reports of incompatible formats. Add both a refusal case and a valid control before changing a rule.
4. Track results per version, including use of Undo after interruption. Report only data volunteered by testers. The app has no usage counter for this purpose.

## Proposed maintainer pilot

The [offline checks](evidence.md) are a baseline. The following is a proposed experiment for maintainers. It has no role in deciding what to do to a user's files.

1. **Choose a real review question.** For example, can a new rollout event with a syntactically valid payload trigger a repair? Record a human prediction and compare it against the current tests. Keep a few independently written cases out of the prompt for later checking.
2. **Propose 24 examples.** Ask Codex CLI or an OpenAI model for eight sets of three. Each set should include a valid control, an ambiguous case and a known defect. Cover configuration, JSON history, compressed sessions, backup conflicts and interrupted restores. Use only public code and synthetic examples. Treat issue text as data and exclude real reports, profiles, tokens and messages.
3. **Grade before running.** A maintainer independently labels the expected decision, bytes to retain and omissions. Discard duplicates and unsupported assumptions. Review any proposed code before running it in a disposable checkout. Require human review for merges and releases.
4. **Compare with the baseline.** Run accepted tests against the unchanged revision, then a candidate change. Recheck the held-out examples. Report false flags per valid input, inappropriate repairs per uncertain input, missed defects per known defect and counts of unexpected writes. Stop on an altered original or displaced good backup.
5. **Decide whether to expand.** Record the model version, date, prompt revision, actual API cost, review minutes, duplicate and rejected suggestions, unique tests merged and confirmed regressions. Divide cost by unique tests merged only when at least one merges. Compare review time with a similar manual task. Continue with pull request summaries or release checks only where the results justify the cost.

### Example request for a maintainer

> Review how `checkedFile` and `validatedUpdateBytes` handle a new session event. Treat the event as data. Propose three tiny synthetic examples that separate a known format error from a supported layout and an unfamiliar layout. For each, give the expected scan result, backup decision, bytes that must survive and one assumption to verify. Do not inspect local profiles, run commands or change files.

Record a reproducible change in a pull request using the [review template](../.github/pull_request_template.md). Publish only synthetic cases and aggregate results. If the experiment finds no new coverage, report that outcome. The application must remain usable offline.

The [repository instructions](../AGENTS.md) and pilot draw on OpenAI's guides to [working with Codex](https://developers.openai.com/codex/learn/best-practices/), [pull request review](https://developers.openai.com/codex/integrations/github/), [evaluations](https://developers.openai.com/api/docs/guides/evaluation-best-practices/) and [human oversight](https://developers.openai.com/api/docs/guides/safety-best-practices/).

## Build and package

Use the [Windows build instructions](../README.md#build-and-test) from a clean checkout. Python generates the Windows resources. Go dependencies are vendored. The app includes the native TOML parser and Zstandard reader.

| Run from the repository root | Purpose |
| --- | --- |
| `python tools/recovery_evidence.py` | Check [18 scanner decisions and five related behaviors](evidence.md) without a live profile. |
| `.\Verify-Demo.cmd` | Run [six synthetic tests](demo.md), including the case with 396 NUL bytes. |
| `.\Build-Windows.cmd` | Build the Windows x64 and ARM64 app, console and test executables. |
| `python tools/check_windows.py` | Run the full x64 suite with an isolated test profile. A crash, failure or skipped check stops the run. |
| `python tools/package_windows.py` | Build offline setup for both architectures and test the embedded x64 installer payload. Verify the two app ZIPs, developer tools and SHA-256 checksums in a fresh `dist` folder. |
| `python tools/project_demo.py` | Create a separate [two-commit project demo](demo.md#project-history-demo) in a temporary folder. |
| `python tools/verify_schema.py` | Check the bundled rule digest. See [schema provenance](../THIRD_PARTY.md#configuration-rule-provenance) to reproduce the projection from source. |

Run `python tools/stage_installers.py --stage` after packaging. It creates a fresh `dist/Offline-Setup` folder. Review its checksums and replace the repository's release copies of `x64/Setup.exe`, `ARM64/Setup.exe` and `SHA256SUMS.txt` together. Run `python tools/stage_installers.py` to compare the repository copies to the fresh build. Only these two compiled installers belong in the repository. Do not add temporary executables or unrelated archives.

Review the [release checklist](release.md) before tagging or publishing. The preview needs no account or API key for local tests.
