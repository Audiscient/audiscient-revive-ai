# Native interface review

Go 1.27.5 on Windows x64 flagged the following conversions in the default `go vet ./...` run. They involve pointer-sized values returned by native functions or supplied in window callbacks. Each needs review of its lifetime, alignment and size in the relevant Windows ABI. This list is a review record. It does not suppress the analyzer.

| Area | Checks for a reviewer |
| --- | --- |
| SQLite result | Check the two-byte length and the lifetime of the SQLite-owned text before the next step or finalize. |
| Certificate verification | Check that the provider chain and certificate structure remain live while the signer name is read. |
| Win32 window callbacks | Confirm the specific message, structure, pointer width and bounds for drawing, sizing and list notifications. |
| Clipboard | Confirm allocation size, lock duration, transfer of ownership and failure cleanup, including the desktop test fixture. |

## Recorded output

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

The independent `go vet -unsafeptr=false ./...` run completed without additional diagnostics. The ordinary vet run still reports the sites above. Review them on both target architectures before a stable release.
