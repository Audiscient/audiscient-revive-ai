# Codex Recovery v3.24.0 · GitHub readiness

> **Historical report for 3.24 only.** See [current test results](../TEST-RESULTS.txt) for 3.29. This review covers the original Windows bundle. The initial 3.24 source draft added an MIT license for original code, third-party notices, contribution guidance and a six-test demonstration. That draft preserved the 3.24 code and historical results. The current release includes fixes.

**Recommendation — start with a private repository. Hold the public Windows download until the test suite runs through and the remaining safety questions are resolved.** Keep the existing three-step workflow and strict validation.

Reviewed December 16, 2026 on Windows x64 using disposable data. The reviewed ZIP has SHA-256 `f1679bad0480bf4556626228cf7681844a88e2b8245bb82f24d12579cf172a5a`. All 333 archive entries passed the ZIP integrity check. The extracted files matched the checksum manifest. The original package is unchanged.

## What the test results mean

| Check | Result | Interpretation |
| --- | --- | --- |
| Published preview selection | 101 passed | Every test named in the preview report passed again. These are part of the 240 below. |
| All packaged Windows tests | 206 passed, 32 failed, 2 skipped | Counted each top-level test once. The runner stopped on panics, so the remaining tests ran in separate batches. |
| Isolated reruns of the 32 failures | 31 failed again, 1 passed | The folder-picker test passed with a separate temporary root outside the profile directory. |
| Diagnostic build with updated examples | 10 failures and 1 skip became passes | Only synthetic input data changed in a scratch copy. No production code or assertions changed. These results do not change the shipped build's scores. |

Twelve of the failures stopped the test program because a test tried to read element zero of an empty result. For example, `core_test.go` assumes a recovery candidate exists at lines 257 and 281. Those tests did not reach their intended checks for confirmation and tampering. This does not demonstrate a desktop crash or lost user data.

### Why the examples matter

Some older tests treat generic JSON objects as complete session records or use settings the current schema does not recognize. The current checker can correctly withhold a backup or repair in those cases. Five tests for the same compressed example passed once it contained a matching session ID and typed, timestamped events. The example still had 281 lines with 396 raw NUL bytes on line 213. Four more failures passed with recognized history records. A configuration test passed with a recognized setting. The skipped TOML case also ran successfully with a supported profile field.

Keep the unfamiliar examples as separate cases that check for a safe refusal. Use valid examples to exercise successful recovery. Every test should check the number of results before indexing a slice and explain which prerequisite failed. Rerun all tests from a clean Windows checkout and review any skips.

## Recommendations recorded for 3.24

1. **Make the full suite reliable.** Keep the focused checks for quick feedback. Add a Windows job that builds from source, runs the full suite and publishes the pass, fail and skip totals. Run it on pushes and pull requests. Block a release on unresolved safety regressions or test crashes.
2. **Show possible backups even when repair is blocked.** One test supplied an empty `settings.json` and a readable counterpart in the backup. The comparison did not offer it as a recovery match. The code currently ties most candidate searches to repair eligibility. Show “Earlier copy available” for inspection when there is a safe, unambiguous match. An empty file can be intentional. Keep repair and installation blocked until independently justified.
3. **Protect the user after a restart.** Quick Undo currently ends when the app closes or a new scan begins. Add one command, **Undo last restore**, with a persistent record of the original, destination and restored hashes. Require confirmation. Refuse to overwrite a file edited since restoration. Keep the original available even after undo. Test a crash between each write and the next startup. Until then, tell users how long Quick Undo lasts in the restore confirmation.
4. **Keep support requests private.** Lead with counts only. Let users explicitly add a masked sample after seeing the preview. A draft attachment may upload before the message is sent. Add a bug-report template that requests the app version, Windows architecture, result label and synthetic reproduction. Tell contributors to keep real chats, settings, raw logs, local paths, databases, tokens, backups and unredacted screenshots out of public issues.
5. **Separate source and downloads.** Keep source, the build script, tests, synthetic inputs and documentation in Git. Make a small Windows x64 download with the app, quick guide and checksums once testing is clean. Put command-line tools, test binaries and other architectures in separate assets. Mark the first public build as a pre-release. Identify the unsigned build and tested architectures clearly.
6. **Confirm the license and public identity.** The archive includes parser and decoder license files but no project-level license. Pick terms before inviting reuse. The embedded configuration rules are described as a projection of the Codex schema. Record the exact upstream revision and changes and review the applicable license and notices. Lead with a distinctive product name and describe compatibility in the README. Put the independent-project notice already in the manual near the download.

## Historical checklist for 3.24

- [ ] Start from a clean source tree. Preserve the synthetic project demo by generating its history during setup or packing it separately. The ZIP contains a real nested `Demo-Project/.git` directory with synthetic commits. A direct add can leave users without the demo contents.
- [ ] Keep an intentional list of sample files. Exclude private profiles, output folders, generated binaries, scan indexes and real exported data. Preserve intentional synthetic database files and test fixtures. Avoid newline conversion on byte-sensitive fixtures.
- [ ] Add a root README with a three-step walkthrough, limits, build and test instructions, one synthetic screenshot and a link to Releases. Distinguish local files and downloaded exports from cloud history.
- [ ] Add a project license if you intend to grant reuse rights, third-party notices, a security policy and private vulnerability reporting. Do not publish the placeholder funding example as active configuration.
- [ ] Build from a fresh checkout. Verify the ZIP and checksums on a clean Windows machine. Test a manually copied backup, one approved file, a changed file, a missing drive, a rollback and a file edited after restoration.

A pattern scan of the package and selected decoded content found no obvious live credentials or personal development paths. The key headers found were detector strings and synthetic examples. The demo Git log uses a synthetic identity. This was a limited check of the release package. A future repository and its entire commit history need a separate review.

## Reproducible failure list

The table lists all 31 tests that failed twice. Locations refer to the original package under `source/`. “Panic” identifies an error in the test program. “Passed with new example” identifies a separate diagnostic result. “Investigate” means the underlying cause has not been settled.

| Test | Source location | Result | Follow-up |
| --- | --- | --- | --- |
| `TestRoundTripTailAndInterior` | `compression310_test.go` line 84 | Assertion | Investigate |
| `TestRecoveryOnlyIntactRecords` | `core_test.go` line 139 | Assertion | Investigate |
| `TestPreservationVerifiedAndOriginalUntouched` | `core_test.go` line 199 | Assertion | Investigate |
| `TestChangedSourceRefusesPreservation` | `core_test.go` line 244 | Assertion | Investigate |
| `TestLivePreparationRequiresExplicitConfirmation` | `core_test.go` line 257 | Panic | Investigate |
| `TestLivePreparationRefusesTamperedOutputAndStaleSource` | `core_test.go` line 281 | Panic | Investigate |
| `TestEarlierRestrictsTargetsAndLocations` | `earlier_test.go` line 63 | Assertion | Investigate |
| `TestEarlierRolloutNameFormatAndAmbiguity` | `earlier_test.go` line 99 | Assertion | Investigate |
| `TestEarlierZeroFilledAndTruncated` | `earlier_test.go` line 127 | Assertion | Investigate |
| `TestEarlierRestoreOneCompressedAndUndo` | `earlier_windows_test.go` line 39 | Assertion | Investigate |
| `TestCompressedDamagedRecoveryExportOnly` | `failsafe_test.go` line 119 | Assertion | Investigate |
| `TestSavedPassNeverAuthorizesRepairOrBadBackup` | `failsafe_test.go` line 167 | Panic | Investigate |
| `TestRestorePreparationUsesValidatedExactPath` | `failsafe_test.go` line 225 | Assertion | Investigate |
| `TestLargeHealthyRolloutWith18MiBRecords` | `failsafe_test.go` line 278 | Assertion | Investigate |
| `TestGuidedExactIncidentSalvage` | `guided_test.go` line 49 | Assertion | Passed with new example |
| `TestGuidedMatchingCopyAcrossFormats` | `guided_test.go` line 90 | Assertion | Passed with new example |
| `TestGuidedPreparedTamperingAndReviewBlock` | `guided_test.go` line 133 | Assertion | Passed with new example |
| `TestGuidedUndoRequiresExactInstalledBytes` | `guided_test.go` line 200 | Assertion | Passed with new example |
| `TestHistorySearchBeforeVerification` | `offline_chain_test.go` line 106 | Assertion | Investigate |
| `TestWindowsLiveOperationsOnlySynthetic` | `platform_windows_test.go` line 52 | Assertion | Investigate |
| `TestWindowsGuidedCompressedLiveSynthetic` | `platform_windows_test.go` line 81 | Assertion | Passed with new example |
| `TestRestorePreviewRequiredAndBoundToExactBackup` | `release_test.go` line 18 | Panic | Investigate |
| `TestRestorePreviewUnavailableForInvalidBackup` | `release_test.go` line 55 | Panic | Investigate |
| `TestRollingAppendUpdatesSameBackup` | `rolling_test.go` line 49 | Panic | Investigate |
| `TestCorruptSourceNeverReplacesGoodBackup` | `rolling_test.go` line 71 | Panic | Investigate |
| `TestRollingConfigProtection` | `rolling_test.go` line 91 | Panic | Investigate |
| `TestBackupRootSeparation` | `rolling_test.go` line 114 | Panic | Passed with new example |
| `TestBackupLockAndExistingCopyRefusesOverwrite` | `rolling_test.go` line 176 | Panic | Passed with new example |
| `TestPaddingDoesNotReplaceGoodBackup` | `rolling_test.go` line 202 | Panic | Passed with new example |
| `TestConfigMissingKeyCannotReplaceEvenWhenLarger` | `rolling_test.go` line 213 | Panic | Passed with new example |
| `TestUpdateAppSnapshotAndCancel` | `update_test.go` line 158 | Assertion | Passed with new example |

## Other results worth tracking

- **TestBackupDialogIsFolderPicker** failed the initial folder comparison under a redirected temporary profile, then passed in two checks outside that profile. Confirm behavior on ordinary and redirected Windows profiles.
- **TestGuidedTOMLFromManagedBackup** skipped with a message about parser availability. Its guard actually tests whether a particular input is trusted. It passed when a supported profile setting replaced the synthetic one. Separate an unavailable parser from incompatible data.
- **TestProjectSalvageGitSignatureVerifierDisabled** uses a POSIX-only test script. Run it on a suitable non-Windows worker.

The packaged Windows test runner accepts a single test name. For a targeted rerun from the extracted folder on a disposable Windows x64 profile, use the following PowerShell command.

```powershell
.\CodexRecovery.Tests.exe -test.run '^TestGuidedExactIncidentSalvage$' -test.v
```

Use `Run-Preview-Checks.cmd` for the selected tests and `Run-Synthetic-Tests.cmd` for the full Windows runner. A panic can stop the latter early. Count every discovered top-level test once when collecting results.

## Reference links

- [GitHub guidance on licensing a repository](https://docs.github.com/en/repositories/managing-your-repositorys-settings-and-features/customizing-your-repository/licensing-a-repository) and [pre-releases](https://docs.github.com/en/repositories/releasing-projects-on-github/managing-releases-in-a-repository)
- [GitHub security policies](https://docs.github.com/en/code-security/how-tos/report-and-fix-vulnerabilities/configure-vulnerability-reporting/add-security-policy) and [private vulnerability reporting](https://docs.github.com/en/code-security/how-tos/report-and-fix-vulnerabilities/configure-vulnerability-reporting/configuring-private-vulnerability-reporting-for-a-repository)
- [Git guidance on embedded repositories](https://git-scm.com/docs/git-add)
- [OpenAI brand guidance](https://openai.com/brand/), [Codex schema](https://github.com/openai/codex/blob/main/codex-rs/core/config.schema.json) and [upstream license](https://github.com/openai/codex/blob/main/LICENSE). The public links show the upstream project today. This review did not identify the precise schema revision used in v3.24.
