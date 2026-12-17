# When should a recovery tool leave a file alone?

Counting zeros cannot answer that question. A compressed file can contain zero bytes in the normal course of encoding. A JSON string can contain the six printable characters `\u0000`. A literal zero byte inside the same string is a format error. Its presence alone cannot tell us what the author meant to write.

## Try the Windows demo

If you have the Windows package or a [local build](../README.md#build-and-test), open `Try-Recovery.cmd`. It makes a fresh `Sample-Codex` folder and a separate `Saved` folder. Keep those folders selected. Choose **Scan files**, select `rollout-gap-demo.jsonl` and choose **Explain result**.

Before trying any repair, see whether you can tell which record is affected, which copy would change and where the original would be kept. Stop there. The demo uses a different file from the line 213 tests below. If any step is unclear, [report the first confusing step](../.github/ISSUE_TEMPLATE/recovery.md) with the app version and Windows architecture. Omit personal paths, logs and screenshots of real sessions.

## Reproduce the result

Use Windows x64 with Go 1.27.5 and Python 3.10 or newer on PATH. From the repository root, run the following in PowerShell.

```powershell
python tools/recovery_evidence.py
```

The [runner](../tools/recovery_evidence.py) builds the selected Go tests from vendored dependencies, sets a temporary profile and checks each named result. It stops if a test fails, disappears, repeats or skips. A passing run prints a short table. [Windows CI](../.github/workflows/recovery-demo.yml) runs the same command and includes that table in the job summary. The tests use fabricated data. They require no account, API key or live assistant.

## One count, three outcomes

Each [compressed fixture](../source/json_parser_test.go) contains 1,473 zero bytes on disk and 396 literal NUL bytes on decoded line 213. The other 280 records parse. The parser checks the position of the NULs before proposing a copy.

| Decoded line 213 | Expected result in the proposed copy | Records retained |
| --- | --- | ---: |
| A line of NULs | Omit the line and report the omission. There is no readable JSON value on that line. | 280 |
| A complete JSON object followed by NULs | Preserve the complete object and remove only the exterior padding. | 281 |
| A quoted value interrupted by NULs | Omit the affected record and flag it for comparison with earlier copies. Joining fragments could invent a message. | 280 |

A [second test](../source/copy_repair_test.go) runs the NUL-only example from four locations, including a manually copied backup. It compares the source and safety copy against the original compressed bytes. It then decompresses the proposed replacement and compares all retained bytes in order with the independently constructed expected output. Recompression by itself cannot establish recovery.

## The 18 input decisions

The [labelled cases](../source/recovery_evidence_windows_test.go) exercise the real scanner and the [protected backup update check](../source/update_scan.go). Every case compares the original bytes after both operations. No human clearance is set for these inputs.

| Group | Six constructed examples | Required outcome |
| --- | --- | --- |
| Valid | TOML, JSON `null`, history, escaped NUL, compressed session, SQLite | Accept the exact bytes for backup. Keep repair disabled. |
| Uncertain | Unexpected setting type, duplicate key, new event type, unfinished final line, empty file, SQLite foreign key inconsistency | Withhold the update and keep repair disabled. Preserve the distinction between readable, unvalidated and under review. |
| Known format defect | Raw NUL in TOML or JSON, a gap in history, plain and compressed session gaps, damaged SQLite page | Confirm a format problem and withhold the update. A known defect does not establish that a replacement is safe. |

Safety copies preserve suspect bytes. A protected backup update has a different purpose. It must keep the last usable version available. The tests check the update decision separately from the ability to save an untouched copy.

## Five additional checks

Two checks cover the compressed examples above. Two [backup checks](../source/backup_review_test.go) cover an edit that keeps the same size and timestamp, the scope of a manual approval, a conflicting change and preservation of earlier versions. The fifth [diagnostic check](../source/recovery_evidence_windows_test.go) changes a private value and the input directory while keeping the syntax and counts fixed. One value resembles an instruction. The paired count summaries and paired masked drafts must match. Declining either preview must call neither preparation nor launch.

## What a pass means

Passing these cases establishes specific behavior on these inputs. It gives no population accuracy estimate, evidence of adoption or guarantee of recovery. A mask can still reveal punctuation, lengths and positions. The cancellation check uses test callbacks and cannot establish how an external model will behave. A passing file check cannot recover absent bytes or prove a cloud conversation is complete.

The [local run record](../TEST-RESULTS.txt) separates the full suite from these overlapping checks. See [known native review items](native-review.md) and the [maintainer pilot](maintenance.md#proposed-maintainer-pilot) before extending this set.
