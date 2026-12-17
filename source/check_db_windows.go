//go:build windows

package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"time"
	"unsafe"
)

// Use only the copy of WinSQLite shipped with Windows. SQLite sees a private
// snapshot, never a live database or any of its live companions.
func databaseCheck(ctx context.Context, b []byte) (bool, error) {
	if e := ctx.Err(); e != nil {
		return false, e
	}
	dir, e := os.MkdirTemp("", "CodexRecovery-DB-")
	if e != nil {
		return false, e
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "check.sqlite")
	if e = verifiedWrite(path, b); e != nil {
		return false, e
	}
	return checkPrivateDatabase(ctx, path)
}
func checkPrivateDatabase(ctx context.Context, path string) (bool, error) {
	if ctx.Err() != nil {
		return false, ctx.Err()
	}
	buf := make([]uint16, 512)
	n, _, _ := kernel.NewProc("GetSystemDirectoryW").Call(uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	if n == 0 || n >= uintptr(len(buf)) {
		return false, errors.New("Windows system directory unavailable")
	}
	dll, e := syscall.LoadDLL(filepath.Join(syscall.UTF16ToString(buf), "winsqlite3.dll"))
	if e != nil {
		return false, errors.New("Windows SQLite is unavailable")
	}
	defer dll.Release()
	proc := map[string]*syscall.Proc{}
	for _, name := range []string{"open_v2", "close", "exec", "prepare_v2", "step", "column_text", "column_bytes", "finalize", "interrupt"} {
		p, err := dll.FindProc("sqlite3_" + name)
		if err != nil {
			return false, errors.New("Windows SQLite is missing a required function")
		}
		proc[name] = p
	}
	var db, stmt uintptr
	file, err := syscall.BytePtrFromString(path)
	if err != nil {
		return false, err
	}
	code, _, _ := proc["open_v2"].Call(uintptr(unsafe.Pointer(file)), uintptr(unsafe.Pointer(&db)), 1, 0)
	if db != 0 {
		defer proc["close"].Call(db)
	}
	if code != 0 || db == 0 {
		return false, errors.New("Could not open the private SQLite snapshot")
	}
	timed, stop := context.WithTimeout(ctx, 30*time.Second)
	defer stop()
	done, exited := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(exited)
		select {
		case <-timed.Done():
			proc["interrupt"].Call(db)
		case <-done:
		}
	}()
	defer func() { close(done); <-exited }()
	config, _ := syscall.BytePtrFromString("PRAGMA trusted_schema=OFF; PRAGMA query_only=ON; PRAGMA temp_store=MEMORY;")
	if rc, _, _ := proc["exec"].Call(db, uintptr(unsafe.Pointer(config)), 0, 0, 0); rc != 0 {
		return false, fmt.Errorf("SQLite settings unavailable (%d)", rc)
	}
	query, _ := syscall.BytePtrFromString("PRAGMA integrity_check(1)")
	code, _, _ = proc["prepare_v2"].Call(db, uintptr(unsafe.Pointer(query)), 0xffffffff, uintptr(unsafe.Pointer(&stmt)), 0)
	if stmt != 0 {
		defer func() {
			if stmt != 0 {
				proc["finalize"].Call(stmt)
			}
		}()
	}
	if code == 0 && stmt != 0 && timed.Err() == nil {
		code, _, _ = proc["step"].Call(stmt)
	}
	if timed.Err() != nil {
		return false, timed.Err()
	}
	if code == 26 {
		return false, errors.New("SQLite did not recognize the private snapshot. Encryption or an incompatible format is possible")
	}
	if code == 11 {
		return false, nil
	}
	if code != 100 {
		return false, fmt.Errorf("SQLite check could not finish (code %d)", code)
	}
	t, _, _ := proc["column_text"].Call(stmt, 0)
	count, _, _ := proc["column_bytes"].Call(stmt, 0)
	if t == 0 || count == 0 {
		return false, errors.New("SQLite returned an empty result")
	}
	if count != 2 {
		return false, nil
	}
	// Copy exactly two UTF-8 bytes while the statement owns this row.
	pair, readable := nativeValue[[2]byte](t)
	if !readable {
		return false, errors.New("SQLite result could not be read safely. Keep this snapshot for review")
	}
	if pair[0] != 'o' || pair[1] != 'k' {
		return false, nil
	}
	end, _, _ := proc["step"].Call(stmt)
	if end != 101 {
		return false, errors.New("Incomplete SQLite check")
	}
	// Full integrity_check also verifies indexes and uniqueness. Foreign
	// keys are a separate test. Do not retain the returned row or names.
	proc["finalize"].Call(stmt)
	stmt = 0
	if timed.Err() != nil {
		return false, timed.Err()
	}
	fk, _ := syscall.BytePtrFromString("PRAGMA foreign_key_check")
	code, _, _ = proc["prepare_v2"].Call(db, uintptr(unsafe.Pointer(fk)), 0xffffffff, uintptr(unsafe.Pointer(&stmt)), 0)
	if code != 0 || stmt == 0 {
		return false, errors.New("Could not validate declared database relationships. Keep this copy for review")
	}
	code, _, _ = proc["step"].Call(stmt)
	if timed.Err() != nil {
		return false, timed.Err()
	}
	if code == 100 {
		return false, errors.New("SQLite structure passed, but a declared foreign key has no matching parent. This can be an application-level inconsistency. Keep the original and compare another snapshot")
	}
	if code != 101 {
		return false, errors.New("The foreign key check could not finish. No corruption inferred")
	}
	return true, nil
}
