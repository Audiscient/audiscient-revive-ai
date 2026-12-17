# Release notes

## 3.29.1 · Windows preview · December 16, 2026

- Use **Suggested folders** in Setup to preview separate local locations. When this version is already installed, Setup can propose a numbered folder. It leaves the earlier installation and backups in place.
- Setup distinguishes occupied version folders, inaccessible drives, invalid folder names and protected data. Errors identify the app or backup field. Selecting a managed copies or store folder in Browse shows its parent before you install.
- Four new setup tests cover old backup paths, occupied folders, invalid paths, protected sources and the backup picker. The package test also performs a second installation with existing folders.

## 3.29.0 · Local preview · December 16, 2026

- Install from the repository using `Offline-Setup/Install.cmd` or copy one matching Setup.exe to a Windows PC. Both installers embed the app, readers, manual and demos. Setup checks local components before writing the installation.
- Project Files reads supported local Git history directly, including long Windows paths, detached commits, packed references and indexed object packs. This replaces the earlier calls to Git. Unsupported history stays visible as a partial result. The original project stays in place.
- Windows messages now use short-lived copies and narrowly scoped replies. Clipboard transfers check size and ownership. SQLite and certificate validation read bounded records while the provider is active.
- Both targets run the default Go static checks. Release tests now compare the names of all runnable tests with their results. Packaging tests run setup and the installed app with no developer tools on the search path.

## 3.28.0 · Windows preview · December 16, 2026

- Project history recovery now recognizes the Windows short and long names for the same Git folder. A different project, parent directory or linked folder remains outside the selected scope.
- Audiscient Corruption Repair is now **Audiscient Revive AI**. The Windows app, file properties, help, transcripts, reports and launchers share the new name.
- The original backup paths, settings, review decisions and restore receipts remain compatible. No migration is needed.
- A new optional offline Windows setup lets you choose the application and backup folders on separate local drives. Run the portable app directly if you prefer.
- Restore and Undo now save and verify a fresh copy of each file they will replace before the first replacement starts. The separate Originals and Ready folders remain available.
- The manual, quick start and README explain the risk of data loss and the difference between routine backups and automatic safety copies.

## 3.27.0 · Windows preview · December 16, 2026

- Belong Recovery is now **Audiscient Corruption Repair**. The app, launchers, Windows file properties, reports, transcript headers and release archives use the new name.
- Existing settings, file reviews, safety copies, backups and restore receipts retain their locations. No migration is needed. Recovery rules are unchanged.

## 3.26.0 · Windows preview · December 16, 2026

- **Clear review** has a dedicated button and context menu action. Review lists eligible files. Cleared rows leave the list, including the final row. Show all lets you reopen a review.
- Chat search checks local session files and separates confirmed format damage from incomplete reads and uncertain layouts. Only issues filters the results without another scan.
- Show rollout in Explorer, Copy rollout path and Verify rollout offline use the source of each search result. Filters and pagination preserve those links.
- CLI chat search includes a file check and supporting details. Tests cover compressed NUL padding, legitimate escapes, changing sources, duplicate titles and the Windows interface.

## 3.25.0 · Windows preview · December 16, 2026

Belong Recovery is the new display name. Existing settings, backup folder names and recovery paths stay compatible.

- Undo the latest restore after reopening the app or scanning again. Windows protects a receipt recording the intended changes. The app checks actual files after an interruption and refuses to overwrite later changes.
- Inspect a matching prior backup for a verified empty file. Finding one does not enable automatic replacement.
- Start a diagnostic question with counts. Include a masked sample explicitly and remove it again before sending.
- Use the updated manual, reproducible schema check, portable app packages, developer tools and isolated Windows tests.

### Limits

Keep independent copies. The receipt covers the most recent Restore run for the selected folders, including the settings assistant's completed batch replacement. It cannot recreate lost originals or reverse an unrelated advanced operation. Closing an interrupted receipt without reversal leaves current files as they are. A separate Safety move may require **File > Reopen safety folder**.

The preview is unsigned. External assistant delivery, live profiles, unusual file systems, Windows ARM64 execution and every possible interruption point have not been tested. Inspect the [test report](TEST-RESULTS.txt) before using it.

### From 3.24

The previous preview's complete run exposed stale fixtures and test assumptions. [The original review](docs/release-review.md) is retained as a historical record. The replacement tests use real record shapes in generated data and explicitly reject mixed or unverifiable cases.
