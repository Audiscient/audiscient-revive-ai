//go:build windows

package main

import (
	"errors"
	"runtime"
	"strings"
	"syscall"
	"unsafe"
)

// Only registered Start apps from OpenAI. The current ChatGPT package kept
// its previous package identity. Match Codex only inside an approved family.
const (
	chatModern  = "OpenAI.Codex_2p2nqsd0c76g0"
	chatClassic = "OpenAI.ChatGPT-Desktop_2p2nqsd0c76g0"
	chatBeta    = "OpenAI.CodexBeta_2p2nqsd0c76g0"
	chatWeb     = "https://chatgpt.com/"
)

var chatIDs = []string{
	chatModern + "!App",
	chatClassic + "!ChatGPT",
	chatClassic + "!App",
	chatBeta + "!App",
}

type chatDestination struct{ family, label string }

func chatPackage(id, label string) (chatDestination, bool) {
	for _, known := range chatIDs {
		if id != known {
			continue
		}
		family, _, _ := strings.Cut(id, "!")
		switch strings.ToLower(strings.TrimSpace(label)) {
		case "codex", "codex (beta)", "codex beta":
			if family == chatModern || family == chatBeta {
				return chatDestination{family, label}, true
			}
		case "chatgpt", "chatgpt classic", "chatgpt (beta)", "chatgpt beta":
			return chatDestination{family, label}, true
		}
	}
	return chatDestination{}, false
}

func desktopOrWeb(display func(string) string, activate func(string) bool, web func(string) error) (chatDestination, error) {
	for _, id := range chatIDs {
		if app, ok := chatPackage(id, display(id)); ok && activate(id) {
			return app, nil
		}
	}
	return chatDestination{label: "ChatGPT website"}, web(chatWeb)
}

// Small, typed Windows COM entry points. Method numbers correspond to
// IShellItem, IApplicationActivationManager and IUIAutomation in the SDK.
type winObject struct{ vtable *[64]uintptr }

//go:uintptrescapes
func (obj *winObject) call(method int, args ...uintptr) bool {
	hr, _, _ := syscall.SyscallN(obj.vtable[method], append([]uintptr{uintptr(unsafe.Pointer(obj))}, args...)...)
	runtime.KeepAlive(obj)
	return int32(hr) >= 0
}
func (obj *winObject) release() {
	if obj != nil {
		obj.call(2)
	}
}

func chatGUID(value string) syscall.GUID {
	var result syscall.GUID
	hr, _, _ := ole.NewProc("CLSIDFromString").Call(ptr(u16(value)), uintptr(unsafe.Pointer(&result)))
	if int32(hr) < 0 {
		return syscall.GUID{}
	}
	return result
}
func createWinObject(class, iface string, kind uintptr) *winObject {
	cls, iid := chatGUID(class), chatGUID(iface)
	var obj *winObject
	hr, _, _ := ole.NewProc("CoCreateInstance").Call(uintptr(unsafe.Pointer(&cls)), 0, kind, uintptr(unsafe.Pointer(&iid)), uintptr(unsafe.Pointer(&obj)))
	if int32(hr) < 0 {
		return nil
	}
	return obj
}
func chatDisplayName(id string) string {
	iid := chatGUID("{43826D1E-E718-42EE-BC55-A1E261C37BFE}")
	var obj *winObject
	hr, _, _ := shell.NewProc("SHCreateItemFromParsingName").Call(ptr(u16("shell:AppsFolder\\"+id)), 0, uintptr(unsafe.Pointer(&iid)), uintptr(unsafe.Pointer(&obj)))
	if int32(hr) < 0 || obj == nil {
		return ""
	}
	defer obj.release()
	var name *uint16
	if !obj.call(5, 0, uintptr(unsafe.Pointer(&name))) || name == nil {
		return ""
	}
	defer ole.NewProc("CoTaskMemFree").Call(uintptr(unsafe.Pointer(name)))
	n, _, _ := kernel.NewProc("lstrlenW").Call(uintptr(unsafe.Pointer(name)))
	if n == 0 || n > 96 {
		return ""
	}
	return syscall.UTF16ToString(unsafe.Slice(name, int(n)))
}

func activateChat(id string) bool {
	if _, ok := chatPackage(id, chatDisplayName(id)); !ok {
		return false
	}
	manager := createWinObject("{45BA127D-10A8-46EA-8AB7-56EA9078943C}", "{2E941141-7F97-4756-BA1D-9DECDE894A3D}", 5)
	if manager == nil {
		// Use the registered Windows Start item when the COM activation
		// class is not available. Never search PATH or run a command line.
		return openStartItem(id)
	}
	defer manager.release()
	ole.NewProc("CoAllowSetForegroundWindow").Call(uintptr(unsafe.Pointer(manager)), 0)
	var pid uint32
	// AO_NOERRORUI. Never include a file, draft, URI or path in launch arguments.
	return manager.call(3, ptr(u16(id)), 0, 2, uintptr(unsafe.Pointer(&pid))) && pid != 0
}

func openStartItem(id string) bool {
	// SHELLEXECUTEINFOW with SEE_MASK_IDLIST | SEE_MASK_FLAG_NO_UI.
	// Resolve the exact AppsFolder item, not a user-entered protocol.
	var pidl uintptr
	hr, _, _ := shell.NewProc("SHParseDisplayName").Call(ptr(u16("shell:AppsFolder\\"+id)), 0, uintptr(unsafe.Pointer(&pidl)), 0, 0)
	if int32(hr) < 0 || pidl == 0 {
		return false
	}
	defer ole.NewProc("CoTaskMemFree").Call(pidl)
	var info struct {
		Size, Mask                          uint32
		Window, Verb, File, Args, Directory uintptr
		Show                                int32
		Instance, Item, Class, ClassKey     uintptr
		HotKey                              uint32
		Icon, Process                       uintptr
	}
	info.Size = uint32(unsafe.Sizeof(info))
	info.Mask = 0x0001 | 0x400 | 0x100
	info.Item, info.Window, info.Show = pidl, ui.hwnd, 1
	done, _, _ := shell.NewProc("ShellExecuteExW").Call(uintptr(unsafe.Pointer(&info)))
	return done != 0
}

func launchChatWeb(address string) error {
	if address != chatWeb {
		return errors.New("Unknown address")
	}
	return openFolder(chatWeb)
}

func packageForPID(pid uint32) string {
	if pid == 0 {
		return ""
	}
	h, e := syscall.OpenProcess(0x1000, false, pid)
	if e != nil {
		return ""
	}
	defer syscall.CloseHandle(h)
	var buf [128]uint16
	length := uint32(len(buf))
	proc := kernel.NewProc("GetPackageFamilyName")
	if proc.Find() != nil {
		return ""
	}
	code, _, _ := proc.Call(uintptr(h), uintptr(unsafe.Pointer(&length)), uintptr(unsafe.Pointer(&buf[0])))
	if code != 0 {
		return ""
	}
	return syscall.UTF16ToString(buf[:])
}
