# A controlled recovery check

The demo starts with synthetic data and an expected output calculated before repair. It exercises the same Go functions as the recovery tool. Reviewers can run it without sharing a local profile.

On Windows, run `Verify-Demo.cmd` in the repository root. Six top-level tests should pass. A missing test, a skip or a failed assertion needs investigation. No cloud model determines these results.

| Test | Assertion |
| --- | --- |
| TestCopyCompressedOffline | A generated Zstandard log contains 281 lines. Line 213 holds 396 raw NULs. Across four source locations, a proposed copy omits one line and retains 280 records. The test compares the entire decoded output with expected bytes and separately compares both originals. |
| TestJSONLine213SameCountsDifferentFindings | An all-NUL line, exterior padding and raw zeros inside a JSON string reach different diagnoses despite matching counts. |
| TestApproveStrictEligibility | A review can permit selected unfamiliar text layouts. Format errors, ambiguous JSON and database problems remain blocked. |
| TestApproveBoundToBytesPathFolderAndStore | Editing the bytes while preserving size and timestamp invalidates the approval. A different path or store cannot inherit it. |
| TestApproveManualBackupAndProtectedHistory | A manual backup remains untouched. A compatible append preserves the previous copy. Conflicting edits stay blocked. |
| TestSampleCompressed396 | A local preview excludes the private test text and original path. Counts-only mode omits the sample. |

## What a pass establishes

The intact bytes in these examples match the expected result. A successful format check cannot establish everything that once existed, determine what caused the problem or prove that another application can open an arbitrary file. Never use a successful demo as permission to overwrite a user's files.

Source locations include [copy repair](../source/copy_repair_test.go), [JSON parsing](../source/json_parser_test.go), [backup approvals](../source/backup_review_test.go) and [masked previews](../source/sample_test.go).

## Project history demo

Run `python tools/project_demo.py` with Git installed. It prints a new temporary directory containing two synthetic commits. Select that directory in Project Files and choose a separate output. Look for the earlier 90 and 96 BPM examples, the missing helper, a NUL inside the working copy and a UTF-16 sample. Excluded media and dependency folders should stay outside the exported source set. No nested repository is checked into this project.
