# Using Audiscient Revive AI

[Return to the README](../README.md) · [Full manual](../MANUAL.txt) · [Quick reference](../START-HERE.txt)

The screenshots show different examples made with synthetic files. Your results will depend on the folders you select.

## Choose your folders

Extract the whole Windows ZIP. `Setup.exe` installs for your Windows account and offers a desktop shortcut. To run directly from the extracted folder, open `AudiscientReviveAI.exe` instead. Neither option requires Git, Go, Python or an online account for local recovery.

In Setup, **Install under** is the parent folder. The v3.29.1 installer adds `Audiscient Revive AI\3.29.1`. In **Save backups and safety copies in**, pick a writable private folder outside the app and source folders. Another physical drive is preferable because a failed drive can take both the live files and their backups with it.

**If setup stops**, click **Suggested folders**, check both paths and click **Install**. A numbered app folder keeps the existing installation intact. To use your previous backups, select the parent of `Codex Recovery Copies` or `CodexRecovery-store`. Setup leaves existing backups in place.

![Windows setup showing the program on C and a separate backup folder on D](images/setup.png)

Both launch options share your Windows user preferences. **File > Properties > Save copies in** changes where future copies go. Existing copies stay where you saved them.

- **Upgrading from Audiscient Corruption Repair or Belong Recovery** — Extract the new package to a fresh folder. Keep `CodexRecovery-store` and `Codex Recovery Copies` in place. The app reuses earlier settings, review decisions, the scan index and safety copies.
- **Uninstalling** — Close the app. Remove only the installed version folder and its shortcut, if created. Retain your personal files, settings and backup folders.

## Make a backup before a problem

1. On **Check files**, select your [local Codex folder](https://developers.openai.com/codex/config-advanced/). On Windows it usually lives at `%USERPROFILE%\.codex`. If you use `CODEX_HOME`, check the path it points to.
2. Check **Save copies in**. Under **Backup source**, you can also select an earlier `.codex` folder you copied yourself.
3. Choose **Scan files**. Compare the current files with any earlier versions. An unfamiliar layout can be valid. An older file can be readable yet still lack recent work.
4. Choose **Back up changes** and confirm the destination. Depending on the scan, the button may say **Create backup** or **Update backup**. Choose **File > Open last backup report** to see what was copied or held back.

The first managed backup may copy all eligible files. Later updates skip identical managed files and preserve previous versions. Conflicting changes stay out of the automatic update. Run backups regularly. A safety copy taken after a crash cannot reconstruct bytes already lost.

## Decide whether a file needs repair

Select a result and choose **Explain result**. Use **Verify offline** to investigate before sharing anything. An interrupted write can leave a partial record, but a database can also recover on its own after an interruption. For background, see [SQLite’s description of atomic commits](https://www.sqlite.org/atomiccommit.html).

**Needs review** can mean Revive AI recognizes the file type but cannot confirm that the layout is safe to back up. Check the source, compare previous copies and consider whether another app was still writing. Right-click to rescan one file after closing the other app.

![A sample history file awaiting review with the Clear review button enabled](images/review.png)

If you trust an eligible file, select **Review**, choose that file and click **Clear review**. The row leaves the review list. That exact version can now pass through the other backup checks. Clearing a review leaves the file unchanged and grants no permission to repair it. Confirmed format errors remain blocked.

To reverse the decision, choose **Show all**, select the **Cleared** row and click **Reopen review**. A change to the file’s contents invalidates the decision, even if size and timestamp stay the same.

### What zero bytes mean

Compressed data can contain zero bytes and still decode correctly. Revive AI checks the decoded text and distinguishes a raw NUL byte from the valid JSON escape `\u0000` and the value `null`.

| Example | What the checker can establish |
| --- | --- |
| A generated session has 396 NULs on an otherwise empty line 213 | In the [automated example](demo.md), a proposed copy omits that line and keeps the other 280 records in their original order. The test compares the decoded bytes and checks that the originals stayed intact. |
| The same number of NULs appears inside a string | The parser can locate the error. The count cannot establish what belonged inside the string. The app avoids guessing missing text or joining fragments into an invented value. |

The checker supports local JSON, JSONL, Zstandard session logs, TOML and SQLite snapshots. Syntax checks cannot prove a conversation is complete. An empty file may have a matching backup available for comparison even if there is too little evidence to declare the file damaged.

## Repair copies

Choose **Review repairs** and check only the files you want. Review the destination, then select **Repair copies**. The app leaves the source in place and opens **Restore** after preparing the copies. You can stop there and inspect the results.

For one file in a backup or safety folder, choose **File > Choose individual files to repair** and select that file directly. You can inspect a proposed repair without restoring the damaged input into Codex first.

Use **File > Open copies folder** to find the repair run under `Codex Recovery Copies`. Keep the whole run, including the folders below, along with your regular backups.

| Folder | Contents |
| --- | --- |
| `Originals` | Untouched copies of the selected inputs, checked against their SHA-256 hashes. |
| `Ready` | Proposed replacements. Inspect omissions and backup dates before selecting them. |
| `Before changes` | Versions saved immediately before Restore or Undo replaces existing files. Each operation gets a separate folder. |

## Restore or undo

> [!WARNING]
> A replacement can bring back older settings or leave out unreadable messages. Verify the source, destination and omitted records. Data loss is possible even if all format checks pass.

1. Close Codex and ChatGPT. Select a proposed replacement and review its details. Confirm that it belongs to the right profile.
2. Check the files you want on **Restore** and choose **Restore selected**. Confirm the destination. The app saves and verifies current copies for the full selection before it starts replacing existing files. If that check fails, replacements do not start.
3. Read each result. A later interruption can leave a partial restore. Keep Codex closed and use **File > Undo last restore** to check what changed before trying again.

![A sample Restore screen reporting eight retained records and one omitted record](images/restore.png)

Undo requires confirmation and can bring back the original damage. It works after a scan or restart with the same folders, Windows account and PC. A changed destination can block reversal. A later restore can replace the last undo record.

## Find a chat or read a downloaded export

For local Codex sessions, open **Chats** and choose **Search chats** with the search box empty. Turn on **Include archive** if needed. Choose **Only issues** to narrow the results. Select a row for the evidence, then right-click **Show rollout in Explorer** to locate its exact session file, even when titles match.

![An archived Codex chat showing a damaged record and its compressed session filename](images/chat-check.png)

For ChatGPT, choose **Chats > Open ChatGPT export**. Select a supported ZIP or conversations JSON file and confirm the private output folder. Revive AI preserves the original download and extracts readable text, `All-chats.csv` and `ChatGPT-report.json`. Check the report for gaps. The app does not infer a link to a local Codex session or change your online account.

## Choose what to share

Scans, backups and repairs work offline. **Ask Codex or ChatGPT** opens an optional preview with diagnostic counts. Review any masked sample carefully. You decide whether to share it.

![Optional request preview with counts only and separate controls for Codex and ChatGPT](images/counts.png)

- **Send to Codex** immediately submits the displayed request through your signed-in command-line tool. Usage may count against your plan.
- **Open ChatGPT** prepares a draft. A file attachment may begin uploading as soon as the chat accepts it, before you send the message.

An assistant’s reply cannot approve a repair or restore. Windows protects the receipt used to resume an interrupted restore. Saved chats, backups and reports may still contain readable personal information. Keep them private and use [synthetic examples for reports](../SECURITY.md).
