# Release checklist

## Before tagging

- [ ] Work from a fresh Git checkout. Confirm that the only compiled executables are the two verified offline installers. Exclude nested repositories, auth files, account data, repair receipts, private archives or user profiles. Check fixture hashes against `tools/fixtures.json`.
- [ ] Review third-party licenses and update `tools/verify_schema.py` when refreshing the upstream schema. Keep the manual in the root and its embedded counterpart identical.
- [ ] Run `python tools/recovery_evidence.py`, `Verify-Demo.cmd`, `Build-Windows.cmd` and `python tools/check_windows.py`. Inspect the full Windows job, failures, skipped checks and any new `go vet` findings. Stop on an unresolved safety regression or crash.
- [ ] Use disposable examples to test a manual backup, one approval, a late edit, a missing drive, a restore, cleanup, restart and Undo. Test the packaged app on a second Windows PC. Record CPU architecture and build signature status.
- [ ] Update release notes and the test report. Verify all archive members and checksums with `python tools/package_windows.py`. Check both Setup.exe and the portable app. Use separate test locations for the app and copies. Verify the shortcut, preserved settings and existing backups. The packager uses a fixed fixture list and refuses to overwrite an existing release.

## GitHub

- [ ] Review changes in a local build before publishing. The workflow uses read-only permissions. Require the Windows job on changes to the default branch when repository settings permit.
- [ ] Review the owner, name, description and visibility. Once published, enable private vulnerability reporting and verify the link as a contributor. Use [GitHub's reporting instructions](https://docs.github.com/en/code-security/how-tos/report-and-fix-vulnerabilities/configure-vulnerability-reporting/configuring-private-vulnerability-reporting-for-a-repository).
- [ ] Mark the first download as a pre-release. Upload the two clearly labelled Windows archives, developer tools and checksums. Verify both repository installers against their matching release ZIPs. Never upload test logs or personal application materials.
- [ ] Check the public page signed out. Confirm the release link, screenshot rendering, independent attribution, license, manual, support route and clean download. Do not claim a tested platform without its own run.

## Verify a download

Open PowerShell in the download folder and run `Get-FileHash -Algorithm SHA256 .\AudiscientReviveAI-v3.29.1-Windows-x64.zip`. Compare the full value with the release checksum list. If it differs, leave the file unopened. A checksum checks consistency. It cannot establish the identity of the publisher.
