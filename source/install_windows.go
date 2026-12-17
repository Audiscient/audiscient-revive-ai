//go:build windows

package main

import (
	"archive/zip"
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// The setup build embeds the verified release and its digest. The portable
// build leaves these empty and never enters setup when it is launched.
var setupPayload []byte
var setupDigest string

const applicationFile = "AudiscientReviveAI.exe"

type installOptions struct {
	parent, output, settings, expected string
	previous                           preferences
	alternate                          int
}

func (o installOptions) destination() string {
	name := version
	if o.alternate >= 2 {
		name += fmt.Sprintf(" (%d)", o.alternate)
	}
	return filepath.Join(o.parent, productName, name)
}

func installPath(s string, driveOK bool) (string, error) {
	s = filepath.FromSlash(withoutFolderQuotes(strings.TrimSpace(s)))
	volume := filepath.VolumeName(s)
	if !filepath.IsAbs(s) || len(volume) != 2 || volume[1] != ':' || strings.ContainsAny(s[2:], ":\x00\r\n") {
		return "", errors.New("Choose an absolute local path with a drive letter")
	}
	for _, part := range strings.Split(s[2:], "\\") {
		if part == "" {
			continue
		}
		switch {
		case strings.EqualFold(part, ".codex"):
			return "", errors.New("This is inside .codex. Choose a separate local folder")
		case managedSetupName(part):
			if driveOK {
				return "", fmt.Errorf("Keep the app outside the recovery folder %q", part)
			}
			return "", fmt.Errorf("Revive manages %q. Select its parent folder or use Suggested folders", part)
		case !filepath.IsLocal(part) || part == "." || strings.TrimRight(part, " .") != part || strings.ContainsAny(part, "<>\"|?*"):
			return "", fmt.Errorf("Windows cannot use the folder name %q. Choose an ordinary folder on a local drive", part)
		}
	}
	path := filepath.Clean(s)
	if !driveOK && filepath.Dir(path) == path {
		return "", errors.New("Choose a folder on the drive for your backups")
	}
	kind, _, _ := kernel.NewProc("GetDriveTypeW").Call(ptr(u16(volume + "\\")))
	if kind != 2 && kind != 3 && kind != 6 {
		return "", fmt.Errorf("Drive %s is not a connected local drive. Reconnect it or use Suggested folders", volume)
	}
	// Inspect the first existing ancestor before creating anything.
	for here := path; ; here = filepath.Dir(here) {
		if _, err := safeExisting(here, true); err == nil {
			break
		} else if !os.IsNotExist(err) || filepath.Dir(here) == here {
			return "", fmt.Errorf("Windows could not access %s. Choose a local, unlinked folder or use Suggested folders. %w", here, err)
		}
	}
	return path, nil
}

func managedSetupName(part string) bool {
	return strings.EqualFold(part, copiesDirectory) || strings.EqualFold(part, "CodexRecovery-store")
}

// The settings store the parent. The two managed children are created by
// Revive. Only adjust a picker selection, where the new value is visible
// before Install. Never silently broaden a typed or saved path.
func setupBackupSelection(path string) (string, string) {
	if path == "" {
		return "", ""
	}
	if managedSetupName(filepath.Base(path)) {
		if _, err := safeExisting(path, true); err == nil {
			parent := filepath.Dir(path)
			if _, err = installPath(parent, false); err == nil {
				return parent, "Selected the parent of the recovery folder. Check the backup path before installing. Existing copies stay in place."
			}
		}
	}
	if filepath.Dir(path) == path {
		return filepath.Join(path, "Revive AI Backups"), "Setup will create a backup folder on that drive."
	}
	return path, ""
}

var errSetupOccupied = errors.New("This app version folder already exists")

// Selecting suggestions only previews paths. Nothing is created until the
// user clicks Install. An occupied version directory is never reused.
func (o installOptions) suggestedFolders() (installOptions, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return o, err
	}
	local := os.Getenv("LOCALAPPDATA")
	copies := []string{
		filepath.Join(home, "Documents", "Revive AI Backups"),
		filepath.Join(home, "Revive AI Backups"),
		filepath.Join(local, "Revive AI Backups"),
	}
	for _, parent := range []string{filepath.Join(local, "Programs"), filepath.Join(home, "Apps")} {
		for _, out := range copies {
			q := o
			q.parent, q.output = parent, out
			for q.alternate = 1; q.alternate <= 50; q.alternate++ {
				err = q.validate()
				if err == nil {
					return q, nil
				}
				if !errors.Is(err, errSetupOccupied) {
					break
				}
			}
		}
	}
	return o, fmt.Errorf("No suggested pair is available. Choose two separate local folders. %w", err)
}

func (o *installOptions) validate() error {
	var err error
	if o.parent, err = installPath(o.parent, true); err != nil {
		return fmt.Errorf("App folder. %w", err)
	}
	if o.output, err = installPath(o.output, false); err != nil {
		return fmt.Errorf("Backup folder. %w", err)
	}
	if !filepath.IsAbs(o.settings) {
		return errors.New("Unable to locate your Windows user settings")
	}
	location := o.destination()
	base := filepath.Dir(location)
	if within(base, o.output) || within(o.output, base) || within(o.settings, base) {
		return errors.New("The app and backup locations overlap. Choose separate folders or use Suggested folders")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	for _, target := range []struct{ field, path string }{{"App folder", location}, {"Backup folder", o.output}} {
		if _, err = guardedDestination(target.path, filepath.Join(home, ".codex")); err != nil {
			return fmt.Errorf("%s. %w. Use Suggested folders for a separate location", target.field, err)
		}
		for _, src := range []struct{ label, path string }{{"Codex", o.previous.Root}, {"project", o.previous.Project}, {"earlier backup", o.previous.Earlier}} {
			if src.path != "" && within(target.path, src.path) {
				return fmt.Errorf("%s. This is inside your saved %s folder. Choose a separate folder or use Suggested folders", target.field, src.label)
			}
		}
	}
	if _, err = installPath(base, true); err != nil {
		return fmt.Errorf("App folder. %w", err)
	}
	if _, err = os.Lstat(location); err == nil {
		return fmt.Errorf("%w at %s. Choose Suggested folders for a separate installation. Existing files will stay in place", errSetupOccupied, location)
	} else if !os.IsNotExist(err) {
		return fmt.Errorf("App folder. Windows cannot check %s. Choose a different Install under location. %w", location, err)
	}
	saved, digest, err := readPreferences(o.settings)
	if err != nil || digest != o.expected || saved != o.previous {
		return errors.New("Settings changed or could not be read. Close Revive AI and reopen setup")
	}
	return nil
}

// No paths are taken from a user-selected archive. Validate the entries
// and require a matching embedded checksum even in an offline install.
func installEntries(payload []byte, digest string) (map[string][]byte, error) {
	if len(payload) == 0 || hash(payload) != digest {
		return nil, errors.New("The built-in package failed verification. Download setup again")
	}
	z, e := zip.NewReader(bytes.NewReader(payload), int64(len(payload)))
	if e != nil {
		return nil, e
	}
	result := map[string][]byte{}
	used := map[string]bool{}
	remaining := int64(64 << 20)
	for _, file := range z.File {
		name := filepath.FromSlash(file.Name)
		key := strings.ToLower(name)
		if !file.Mode().IsRegular() || !filepath.IsLocal(name) || name != filepath.Clean(name) || strings.ContainsAny(name, ":\x00\r\n") || used[key] || file.UncompressedSize64 > uint64(remaining) {
			return nil, errors.New("Invalid setup package entry")
		}
		used[key] = true
		stream, err := file.Open()
		if err != nil {
			return nil, err
		}
		data, err := io.ReadAll(io.LimitReader(stream, remaining+1))
		stream.Close()
		remaining -= int64(len(data))
		if err != nil || remaining < 0 || uint64(len(data)) != file.UncompressedSize64 {
			return nil, errors.New("Incomplete setup package")
		}
		result[name] = data
	}
	if !bytes.HasPrefix(result[applicationFile], []byte("MZ")) || len(result["MANUAL.txt"]) == 0 || len(result["LICENSE"]) == 0 || len(result["RUNTIME.txt"]) == 0 || len(result["Verify-Offline.cmd"]) == 0 {
		return nil, errors.New("Required app files missing")
	}
	return result, nil
}

// A new version gets its own directory. Never merge into a directory that
// already exists. The only settings field setup changes is Save copies in.
func (o installOptions) install(payload []byte, digest string) (string, error) {
	files, err := installEntries(payload, digest)
	if err != nil {
		return "", err
	}
	if err = o.validate(); err != nil {
		return "", err
	}
	if err = verifyRuntime(); err != nil {
		return "", err
	}
	dest := o.destination()
	if err = safeMkdir(o.output); err != nil {
		return "", fmt.Errorf("Backup folder. Could not create %s. Choose a writable folder or use Suggested folders. %w", o.output, err)
	}
	probe, err := os.CreateTemp(o.output, ".revive-write-test-*")
	if err != nil {
		return "", fmt.Errorf("Backup folder. Cannot write to %s. Choose a writable folder or use Suggested folders. %w", o.output, err)
	}
	err = probe.Close()
	if err != nil {
		return "", err
	}
	if err = os.Remove(probe.Name()); err != nil {
		return "", err
	}
	if err = safeMkdir(filepath.Dir(dest)); err != nil {
		return "", fmt.Errorf("App folder. Cannot create %s. Choose a writable location or use Suggested folders. %w", filepath.Dir(dest), err)
	}
	temp, err := os.MkdirTemp(filepath.Dir(dest), ".setup-")
	if err != nil {
		return "", fmt.Errorf("App folder. Cannot write under %s. Use Suggested folders for a local installation. %w", filepath.Dir(dest), err)
	}
	// Remove only files created by this attempt on failure. Never remove a
	// destination tree or traverse an untrusted directory during rollback.
	var written []string
	published := false
	defer func() {
		if published {
			return
		}
		for _, p := range written {
			if _, e := safeExisting(p, false); e == nil {
				os.Remove(p)
			}
		}
		for _, p := range written {
			for dir := filepath.Dir(p); dir != temp && within(dir, temp); dir = filepath.Dir(dir) {
				os.Remove(dir)
			}
		}
		os.Remove(temp)
	}()
	for name, data := range files {
		p := filepath.Join(temp, name)
		if !within(p, temp) {
			return "", errors.New("Invalid destination")
		}
		if err = verifiedWrite(p, data); err != nil {
			return "", fmt.Errorf("Could not verify %s. %w", name, err)
		}
		written = append(written, p)
	}
	if err = o.validate(); err != nil {
		return "", err
	}
	if _, err = safeExisting(temp, true); err != nil {
		return "", err
	}
	ok, _, moveErr := moveFile.Call(ptr(u16(temp)), ptr(u16(dest)), 8)
	if ok == 0 {
		return "", fmt.Errorf("Could not install in the selected folder. %w", moveErr)
	}
	published = true
	app := filepath.Join(dest, applicationFile)
	if !matchesCopy(app, hash(files[applicationFile]), int64(len(files[applicationFile]))) {
		return "", errors.New("Installed app could not be verified. Do not run this copy")
	}
	prefs := o.previous
	prefs.Out = o.output
	if prefs != o.previous {
		if _, err = savePreferences(o.settings, o.expected, prefs); err != nil {
			return app, fmt.Errorf("App installed. Save the backup folder in File > Properties before use. %w", err)
		}
	}
	return app, nil
}
