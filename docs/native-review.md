# Native interface review

## Version 3.29

The default `go vet ./...` check now runs on both Windows targets. The build keeps all analyzers enabled. Static checks cannot prove memory safety.

| Boundary | What changed |
| --- | --- |
| Window messages | Check alignment, committed data pages, length and control identity. Copy known fixed-width records synchronously. Write only the two fields Windows expects for menu dimensions, tracking size or text colors. |
| SQLite | Read exactly two bytes of the current row after the byte count check. An unreadable result stops validation before the next step. |
| WinTrust | Check the provider header size and context location while the provider owns them. Refuse an absent signer or unknown publisher. |
| Clipboard | Check the allocated block and capacity, copy while locked, check unlock, transfer ownership only on success and free unsuccessful allocations. |

The native owner must keep the buffer alive throughout a synchronous copy. Page checks alone cannot establish the lifetime of an external object. Tests check layout and bounds, incorrect senders, a synthetic unsigned file and a disposable memory block. They leave the user's clipboard alone. A physical Windows on Arm test and independent review of provider behavior are still outstanding.

## Historical review

In version 3.28, Go 1.27.5 on Windows x64 flagged the following conversions in the default `go vet ./...` run. They involve pointer-sized values returned by native functions or supplied in window callbacks. Each needs review of its lifetime, alignment and size in the relevant Windows ABI. This list is a review record. It does not suppress the analyzer.

| Area | Checks for a reviewer |
| --- | --- |
| SQLite result | Check the two-byte length and the lifetime of the SQLite-owned text before the next step or finalize. |
| Certificate verification | Check that the provider chain and certificate structure remain live while the signer name is read. |
| Win32 window callbacks | Confirm the specific message, structure, pointer width and bounds for drawing, sizing and list notifications. |
| Clipboard | Confirm allocation size, lock duration, transfer of ownership and failure cleanup, including the desktop test fixture. |

## Archived findings from 3.28

```text
check_db_windows.go:115:21: possible misuse of unsafe.Pointer
codex_install_windows.go:101:5: possible misuse of unsafe.Pointer
gui_windows.go:1311:25: possible misuse of unsafe.Pointer
gui_windows.go:1326:43: possible misuse of unsafe.Pointer
gui_windows.go:1339:19: possible misuse of unsafe.Pointer
gui_windows.go:1360:18: possible misuse of unsafe.Pointer
gui_windows.go:1363:37: possible misuse of unsafe.Pointer
gui_windows.go:1374:35: possible misuse of unsafe.Pointer
gui_windows.go:1384:24: possible misuse of unsafe.Pointer
navigation_windows.go:90:30: possible misuse of unsafe.Pointer
sample_clipboard_windows.go:55:29: possible misuse of unsafe.Pointer
desktop_windows_test.go:90:28: possible misuse of unsafe.Pointer
```

The independent `go vet -unsafeptr=false ./...` run completed without additional diagnostics. That run described the earlier build. Version 3.29 runs the default checks on each target.
