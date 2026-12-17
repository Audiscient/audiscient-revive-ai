package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// A diagnostic snapshot cannot grant permission to restore, move or back up
// a main database separately from its log. Leave dbIdle strict on those paths.
const databaseProbeLimit int64 = 512 << 20

type databaseObservation struct {
	Companions     string
	Copied, Passed bool
	WALHash        string
}
type databasePart struct {
	suffix string
	info   os.FileInfo
	digest string
	header []byte
	zeros  int
}

func (p *databasePart) copyInto(ctx context.Context, src, dest string) error {
	r, e := os.Open(src)
	if e != nil {
		return e
	}
	defer r.Close()
	a, e := r.Stat()
	if e != nil || !os.SameFile(p.info, a) || !unchanged(r, p.info) {
		return errors.New("file changed before reading")
	}
	w, e := os.OpenFile(dest, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if e != nil {
		return e
	}
	defer w.Close()
	sum := sha256.New()
	buf := make([]byte, 256<<10)
	var count int64
	for count < a.Size() {
		if e = ctx.Err(); e != nil {
			return e
		}
		n, err := io.ReadFull(r, buf[:min(int64(len(buf)), a.Size()-count)])
		if err != nil {
			return err
		}
		if count == 0 {
			p.header = bytes.Clone(buf[:min(100, n)])
		}
		p.zeros += bytes.Count(buf[:n], []byte{0})
		if _, err = w.Write(buf[:n]); err != nil {
			return err
		}
		sum.Write(buf[:n])
		count += int64(n)
	}
	if e = w.Close(); e != nil {
		return e
	}
	p.digest = hex.EncodeToString(sum.Sum(nil))
	if !unchanged(r, a) || !matchesCopy(dest, p.digest, count) {
		return errors.New("snapshot could not be verified")
	}
	return nil
}

func (p databasePart) same(ctx context.Context, path string) bool {
	st, e := safeExisting(path+p.suffix, false)
	if p.info == nil {
		return os.IsNotExist(e)
	}
	if e != nil || !os.SameFile(st, p.info) || st.Size() != p.info.Size() || !st.ModTime().Equal(p.info.ModTime()) {
		return false
	}
	if p.digest == "" {
		return true
	}
	h, _, e := digestSalvagePath(ctx, path+p.suffix)
	return e == nil && h == p.digest
}

func plausibleLog(main, wal databasePart) bool {
	if wal.info == nil || wal.info.Size() == 0 {
		return true
	}
	if len(main.header) < 100 || main.header[18] != 2 || main.header[19] != 2 || len(wal.header) < 32 {
		return false
	}
	page := int64(binary.BigEndian.Uint16(main.header[16:18]))
	if page == 1 {
		page = 65536
	}
	magic := binary.BigEndian.Uint32(wal.header)
	return (magic == 0x377f0682 || magic == 0x377f0683) && page >= 512 && page <= 65536 && page&(page-1) == 0 && int64(binary.BigEndian.Uint32(wal.header[8:12])) == page && (wal.info.Size()-32)%(24+page) == 0
}

// Windows SQLite opens only a private copy. A fresh shared-memory index
// is built in scratch if required. No source receives a checkpoint or SQL.
func inspectDatabaseSet(ctx context.Context, path string, f Finding) Finding {
	obs := new(databaseObservation)
	f.Database = obs
	f.Encoding = "SQLite"
	f.Status = notValidated
	f.VerifiedIssue, f.CanBackup, f.CanInstall, f.CanIsolate = false, false, false, false
	fail := func(why string) Finding {
		f.Detail = why
		if obs.Companions != "" {
			f.Detail += "  Found " + obs.Companions + ". Keep the database and companions together."
		}
		return f
	}
	parts := []databasePart{{suffix: ""}, {suffix: "-wal"}, {suffix: "-shm"}, {suffix: "-journal"}}
	names := []string{}
	var total int64
	for i := range parts {
		p := &parts[i]
		st, e := safeExisting(path+p.suffix, false)
		if i != 0 && os.IsNotExist(e) {
			continue
		}
		if e != nil {
			return fail("Cannot safely read the database or its " + p.suffix + " companion. Check access and links before rescanning.")
		}
		p.info = st
		if i != 0 {
			names = append(names, fmt.Sprintf("%s (%d bytes)", p.suffix, st.Size()))
		}
		if i < 2 {
			total += st.Size()
		}
	}
	obs.Companions = strings.Join(names, ", ")
	if obs.Companions == "" && parts[0].info.Size() <= maxFile {
		return fail("The database file set changed. Right-click and rescan the file.")
	}
	if total > databaseProbeLimit || total < 0 {
		return fail("The database and WAL exceed the 512 MiB private check limit. Size alone is not evidence of damage.")
	}
	if parts[3].info != nil && parts[3].info.Size() > 0 {
		return fail("A rollback journal may contain recovery data or be left over. Close Codex and rescan. No journal was replayed.")
	}
	if parts[0].info.Size() == 0 {
		return fail("The main file is empty. A new database can start empty. No consistency verdict is possible.")
	}
	if ctx.Err() != nil {
		return fail("Check canceled.")
	}
	temp, e := safeRoot(os.TempDir())
	if e != nil || within(temp, filepath.Dir(path)) {
		return fail("No separate temporary folder is available for the private check.")
	}
	if cp := protectedCopy.Load(); cp != nil && within(temp, *cp) {
		return fail("Choose a temporary folder outside the backup.")
	}
	dir, e := os.MkdirTemp(temp, "CodexRecovery-Probe-")
	if e != nil {
		return fail("Cannot create a temporary SQLite snapshot. Check free space and permissions.")
	}
	scratch := filepath.Join(dir, "probe.sqlite")
	defer func() {
		for _, p := range parts {
			os.Remove(scratch + p.suffix)
		}
		os.Remove(dir)
	}()
	for i := 0; i < 2; i++ {
		p := &parts[i]
		if p.info != nil {
			if e = p.copyInto(ctx, path+p.suffix, scratch+p.suffix); e != nil {
				return fail("Could not copy a stable database set. Close Codex, check permissions and available space, then rescan.")
			}
		}
	}
	if !bytes.HasPrefix(parts[0].header, []byte("SQLite format 3\x00")) {
		return fail("The main file has no standard SQLite header. Check for encryption or a different file type.")
	}
	if !plausibleLog(parts[0], parts[1]) {
		return fail("The WAL shape does not match this database. It may still be writing or belong to another version. Close Codex and rescan.")
	}
	if why := walConcern(ctx, scratch+"-wal", parts[1]); why != "" {
		return fail(why)
	}
	ok, err := checkPrivateDatabase(ctx, scratch)
	for _, p := range parts {
		if ctx.Err() != nil || !p.same(ctx, path) {
			return fail("The database set changed or could not be verified. No conclusion. Rescan after writes finish.")
		}
	}
	f.SHA256 = parts[0].digest
	f.ZeroBytes = parts[0].zeros
	obs.WALHash = parts[1].digest
	obs.Copied = true
	if err != nil {
		return fail("Private SQLite check incomplete. " + err.Error())
	}
	if !ok {
		return fail("SQLite reported a problem on the snapshot. Compare an independent backup. The snapshot alone cannot confirm source damage.")
	}
	obs.Passed = true
	if obs.Companions == "" {
		return fail("SQLite integrity and foreign key checks passed on a private copy. Above 128 MiB this is a check only.")
	}
	return fail("SQLite integrity and foreign key checks passed on a private snapshot. A companion can remain after shutdown. The check cannot verify every transaction. Single-file changes are blocked.")
}
