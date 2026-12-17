# Audiscient Revive AI

*Detect. Repair. Recover.*

Audiscient Revive AI is an independent Windows app for backing up local OpenAI Codex files, checking them for damage and repairing copies. It can also extract readable conversations from a [downloaded ChatGPT export](https://help.openai.com/en/articles/7260999-exporting-your-chatgpt-history-and-data). It cannot recover missing cloud chats or restore an entire account.

[Quick start](#get-started-on-windows) · [Illustrated guide](docs/guide.md) · [Get help](#get-help) · [Check the evidence](#check-the-evidence) · [Build from source](#build-and-test)

## Why this exists

If your computer freezes while Codex is saving a session, the last record may be incomplete. A normal shutdown alone does not prove damage. Revive AI checks the file, explains the evidence and looks for an earlier copy you can compare.

> [!WARNING]
> **Data loss is always possible. Back up while your files are healthy.** Revive AI automatically saves and verifies safety copies before corrections. A copy made after a crash can preserve only what survived. Check for older settings and missing messages before you restore.

## Get started on Windows

This is an unsigned Windows preview. OpenAI has not endorsed this project.

**Using the repository download?** Extract the full folder and open [Offline-Setup](Offline-Setup/START-HERE.txt). Double-click `Install.cmd` to select the matching installer automatically. Setup works without a network connection. The two installers are also available directly in `Offline-Setup/x64` and `Offline-Setup/ARM64`.

**Using a portable ZIP?**

1. **Extract the Windows package.** Use the x64 ZIP on Intel or AMD. ARM64 was cross-compiled and still needs a hardware test. The [release page](https://github.com/Audiscient/audiscient-revive-ai/releases) lists published versions.
2. **Try the demo first.** Open `Try-Recovery.cmd` and choose **Scan files**. Each run uses [fresh sample files](docs/evidence.md#try-the-windows-demo). Close the demo before switching to your own files.
3. **Choose how to run the app.** Open `Setup.exe` to choose separate app and backup locations, or run `AudiscientReviveAI.exe` directly. Choose a private backup folder outside the app and the folder being scanned, ideally on a different physical drive.

**If setup stops**, click **Suggested folders**, check both paths and click **Install**. A numbered app folder keeps the existing installation intact. To use your previous backups, select the parent of `Codex Recovery Copies` or `CodexRecovery-store`. Setup leaves existing backups in place.

## Back up and recover

| Goal | What to do |
| --- | --- |
| Keep a healthy backup | In **Check files**, choose your Codex folder and where to save copies. Click **Scan files**, then **Back up changes** and confirm. Run this regularly. There is no automatic schedule. |
| Check a possible problem | Select the file and choose **Explain result**. **Needs review** means the check was inconclusive. [Review the evidence](docs/guide.md#decide-whether-a-file-needs-repair) before changing anything. |
| Repair a copy | Choose **Review repairs**, check only the files you want and select **Repair copies**. Revive AI saves verified originals and prepares separate replacements. |
| Put a copy back | Review any omissions and close Codex and ChatGPT. On **Restore**, select the replacements. Choose **Restore selected**, check the destination and confirm. |
| Read a ChatGPT export | Choose **Chats > Open ChatGPT export** and select the downloaded ZIP or conversation JSON file. The recovered text stays local. |

![Check files showing a settings error and a recoverable session in a sample scan](docs/images/check.png)

## What runs offline

The app includes its JSON, TOML, Zstandard and Git history readers. It uses Windows SQLite and data protection. No Python, Go, Git, Windows SDK or deployment kit is needed to install or use local recovery. Run `Verify-Offline.cmd` for a local check with synthetic data. See [runtime requirements](RUNTIME.txt).

**Project Files** reads the selected folder and up to ten reachable local commits. A missing or unsupported Git object produces a warning. Review the exported versions before copying anything back. The app never checks out a commit or executes a repository hook. Online assistants and external editors are optional.

## Get help

- Press **F1** in the app or open the [user manual](MANUAL.txt). See [where to find your safety copies](docs/guide.md#repair-copies).
- **If a restore stops**, keep Codex closed and retain the full backup folder. Open **File > Undo last restore** to [inspect what changed](docs/guide.md#restore-or-undo). Undo can bring the original damage back.
- Report bugs through **GitHub Issues** using the [Recovery behavior template](.github/ISSUE_TEMPLATE/recovery.md) and a made-up example. See [security and data safety](SECURITY.md) for sensitive reports. Keep real chats, backups, credentials and personal paths out of issues.

Checks and repairs work offline. [Optional AI assistance](docs/guide.md#choose-what-to-share) can send data outside your computer. Review the preview first. An attachment may start uploading as soon as ChatGPT accepts it.

## Check the evidence

A session log has **396 raw NUL bytes on line 213**. Should you remove them? Their position matters. If they follow a complete JSON object, a repaired copy can keep the object. If they fall inside a message, joining the two sides could invent text. Revive AI leaves that record out of the proposed copy and reports the omission. The original stays available for comparison.

Run `python tools/recovery_evidence.py` from the repository root with the [Windows tools below](#build-and-test). This offline check uses 18 fabricated inputs and five additional tests. It checks when to leave a file alone, when to withhold a backup update and what survives recovery. No account, API key or personal files are needed.

See [the cases and their limits](docs/evidence.md) or [how to contribute a new case](docs/maintenance.md#proposed-maintainer-pilot).

## Build and test

For development, use Windows x64 with Git for Windows, Go 1.27.5 and Python 3.10 or newer. We used Python 3.13.15 for this build. Git creates synthetic test projects. Open PowerShell in the repository root. Close Codex and ChatGPT before running the full test suite.

```powershell
.\Verify-Demo.cmd
.\Build-Windows.cmd
python tools/check_windows.py
```

The [six demo checks](docs/demo.md) use synthetic data. The build creates `AudiscientReviveAI.exe` in the repository root. See the [test report](TEST-RESULTS.txt), [release notes](CHANGELOG.md) and [packaging instructions](docs/maintenance.md#build-and-package) for details. The [native Windows review](docs/native-review.md) explains how the earlier pointer warnings were addressed and which checks still need hardware.

## Maintainer and license

Brandon Belong develops and maintains Audiscient Revive AI. To contribute, start with the [contribution guide](CONTRIBUTING.md) and [current testing priorities](docs/maintenance.md#next-checks).

Copyright © 2026 Brandon Belong. Original code uses the [MIT License](LICENSE). Bundled components retain their [own licenses and notices](THIRD_PARTY.md).

## Code signing policy

**The Windows previews released so far are unsigned.** Audiscient Revive AI is applying to the SignPath Foundation for code signing. Approval is pending. The following attribution applies only to future releases explicitly marked as signed under this program.

Free code signing provided by [SignPath.io](https://signpath.io/), certificate by [SignPath Foundation](https://signpath.org/).

[Brandon Belong](https://github.com/Audiscient) is the maintainer, committer, reviewer and signing approver. He reviews outside contributions and must manually approve each signing request for a release built from this repository by GitHub Actions.

### Privacy policy

Scans, backups and repairs run locally. Revive AI transfers information to other systems only when the user requests it. [Optional diagnostics](docs/guide.md#choose-what-to-share) let you review what you share. Sending to Codex submits the request immediately. Opening a ChatGPT draft with an attachment can start an upload before you send the message. See the [OpenAI privacy policy](https://openai.com/policies/privacy-policy/) and our [data safety guidance](SECURITY.md#data-boundaries).
