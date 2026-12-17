//go:build windows

package main

import (
	"context"
	"encoding/binary"
	"errors"
	"os"
	"strings"
	"syscall"
	"testing"
	"time"
	"unsafe"
)

func TestChatDesktopRoute(t *testing.T) {
	for _, tc := range []struct {
		name, modern, classic, fail, want string
		broken                            bool
	}{
		{"modern first", "ChatGPT", "ChatGPT Classic", "", chatModern, false},
		{"classic when modern absent", "", "ChatGPT Classic", "", chatClassic, false},
		{"activation failed", "ChatGPT", "ChatGPT Classic", chatModern, chatClassic, false},
		{"verified Codex desktop", "Codex", "", "", chatModern, false},
		{"missing app", "", "", "", "", false},
		{"no working app", "ChatGPT", "", chatModern, "", false},
		{"broken browser", "", "", "", "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			attempts, web := 0, 0
			app, err := desktopOrWeb(func(id string) string {
				if id == chatModern+"!App" {
					return tc.modern
				}
				if id == chatClassic+"!ChatGPT" {
					return tc.classic
				}
				return ""
			}, func(id string) bool {
				attempts++
				if id == chatModern+"!App" && tc.modern != "ChatGPT" && tc.modern != "Codex" {
					t.Fatal("attempted unrelated app")
				}
				return !strings.HasPrefix(id, tc.fail+"!")
			}, func(address string) error {
				web++
				if address != "https://chatgpt.com/" {
					t.Fatal("web request contains a query")
				}
				if tc.broken {
					return errors.New("browser unavailable")
				}
				return nil
			})
			if app.family != tc.want || (err != nil) != tc.broken || web > 1 || (web != 0) != (tc.want == "") || tc.want == chatModern && attempts != 1 {
				t.Fatal(app, err, attempts, web)
			}
		})
	}
	for _, id := range []string{"ChatGPT.exe", "OpenAI.Codex_fake!App", chatModern + "!Other", chatModern + "!App.exe"} {
		if _, ok := chatPackage(id, "ChatGPT"); ok {
			t.Fatal("accepted app by display name alone")
		}
	}
}

func TestChatClipboardFileAndText(t *testing.T) {
	root, out := t.TempDir(), t.TempDir()
	draft := reviewDraft{"Check 396 NULs on line 213.\r\n[00 x 396]", "Check-damage-line-213.txt"}
	path, e := draft.save(out, root, root)
	if e != nil {
		t.Fatal(e)
	}
	b, txt, e := sampleClipboardData(draft, path)
	if e != nil || len(b) < 24 || binary.LittleEndian.Uint32(b) != 20 || b[16] != 1 || b[len(b)-4] != 0 || b[len(b)-2] != 0 {
		t.Fatal("invalid file list", e)
	}
	// Validate the memory representation with the Shell API. Never open
	// the user's clipboard or send a keystroke in the test suite.
	mem, _, _ := kernel.NewProc("GlobalAlloc").Call(0x42, uintptr(len(b)))
	if mem == 0 {
		t.Fatal("allocation")
	}
	defer kernel.NewProc("GlobalFree").Call(mem)
	dst, _, _ := kernel.NewProc("GlobalLock").Call(mem)
	if dst == 0 {
		t.Fatal("lock")
	}
	copy(unsafe.Slice((*byte)(unsafe.Pointer(dst)), len(b)), b)
	kernel.NewProc("GlobalUnlock").Call(mem)
	var f [1024]uint16
	count, _, _ := shell.NewProc("DragQueryFileW").Call(mem, 0xFFFFFFFF, 0, 0)
	size, _, _ := shell.NewProc("DragQueryFileW").Call(mem, 0, uintptr(unsafe.Pointer(&f[0])), uintptr(len(f)))
	if count != 1 || size == 0 || syscall.UTF16ToString(f[:]) != path {
		t.Fatal("wrong attachment")
	}
	decoded := make([]uint16, len(txt)/2)
	for i := range decoded {
		decoded[i] = binary.LittleEndian.Uint16(txt[i*2:])
	}
	if syscall.UTF16ToString(decoded) != draft.text {
		t.Fatal("clipboard text differs")
	}
	if e = os.WriteFile(path, []byte("replacement"), 0600); e != nil {
		t.Fatal(e)
	}
	if _, _, e := sampleClipboardData(draft, path); e == nil {
		t.Fatal("accepted changed file")
	}
	if files, text, e := sampleClipboardData(reviewDraft{text: "Counts only"}, ""); e != nil || len(files) != 0 || len(text) == 0 {
		t.Fatal("unexpected counts-only attachment")
	}
}

func TestChatPasteGuards(t *testing.T) {
	for _, label := range []string{"Ask anything", "Message ChatGPT…", "Ask ChatGPT", "Ask Codex", "Message Codex…"} {
		if !labeledChatBox("", label, "") {
			t.Fatal(label)
		}
	}
	for _, label := range []string{"", "Search chats", "Password", "Codex terminal", "Address", "Email", "Editor"} {
		if labeledChatBox("", label, "") {
			t.Fatal(label)
		}
	}
	if !labeledChatBox("prompt-textarea", "", "") || labeledChatBox("prompt-textarea", "search", "") {
		t.Fatal("ambiguous editor")
	}
	keys := pasteShortcut()
	if unsafe.Sizeof(keys[0]) != 40 || keys[0].Key != 17 || keys[1].Key != 'V' || keys[2].Key != 'V' || keys[3].Key != 17 {
		t.Fatal("unexpected shortcut")
	}
	for i, k := range keys {
		if k.Kind != 1 || (k.Flags == 2) != (i >= 2) {
			t.Fatal("unbalanced key input")
		}
	}
	for _, test := range []string{"approved", "draft", "moved", "clipboard", "file", "untrusted", "modifier", "late focus", "cancel", "web"} {
		t.Run(test, func(t *testing.T) {
			pasted, lookups := 0, 0
			app := chatDestination{chatModern, "ChatGPT"}
			if test == "web" {
				app.family = ""
			}
			ctx, stop := context.WithTimeout(context.Background(), 200*time.Millisecond)
			defer stop()
			if test == "cancel" {
				stop()
			}
			ops := pasteChecks{
				front: func() uintptr {
					if test == "moved" && lookups >= 1 || test == "late focus" && lookups >= 3 {
						return 9
					}
					return 8
				},
				family: func(h uintptr) string {
					if test == "untrusted" || h != 8 {
						return "SomeOtherApp"
					}
					return chatModern
				},
				sequence: func() uintptr {
					if test == "clipboard" && lookups >= 3 {
						return 3
					}
					return 2
				},
				empty: func(string) bool {
					lookups++
					if test == "draft" {
						stop()
						return false
					}
					return true
				},
				intact: func() bool { return test != "file" },
				ready: func() bool {
					if test == "modifier" {
						stop()
						return false
					}
					return true
				},
				paste: func() bool { pasted++; return true },
			}
			msg := waitForChat(ctx, 7, app, 2, ops, time.Millisecond)
			if pasted > 1 || (pasted == 1) != (test == "approved") {
				t.Fatal(pasted, msg)
			}
			if (test == "untrusted" || test == "web") && lookups > 0 {
				t.Fatal("queried unrelated controls")
			}
		})
	}
}
