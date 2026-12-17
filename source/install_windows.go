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
}

func (o installOptions) destination() string {
	return filepath.Join(o.parent, productName, version)
}

func installPath(s string, driveOK bool) (string, error) {
	s = filepath.FromSlash(withoutFolderQuotes(strings.TrimSpace(s)))
	volume := filepath.VolumeName(s)
	if !filepath.IsAbs(s) || len(volume) != 2 || volume[1] != ':' || strings.ContainsAny(s[2:], ":\x00\r\n") {
		return "", errors.New("Choose an absolute local path with a drive letter")
	}
	for _, part := range strings.Split(s[2:], "\\") {
		if part != "" && (!filepath.IsLocal(part) || part == "." || strings.TrimRight(part, " .") != part || strings.EqualFold(part, ".codex") || strings.EqualFold(part, "CodexRecovery-store") || strings.EqualFold(part, copiesDirectory)) {
			return "", errors.New("Choose a normal folder outside Codex and its recovery data")
		}
	}
	path := filepath.Clean(s)
	if !driveOK && filepath.Dir(path) == path {
		return "", errors.New("Choose a folder on the drive for your backups")
	}
	kind, _, _ := kernel.NewProc("GetDriveTypeW").Call(ptr(u16(volume + "\\")))
	if kind != 2 && kind != 3 && kind != 6 {
		return "", errors.New("Choose a connected local drive")
	}
	// Inspect the first existing ancestor before creating anything.
	for here := path; ; here = filepath.Dir(here) {
		if _, err := safeExisting(here, true); err == nil {
			break
		} else if !os.IsNotExist(err) || filepath.Dir(here) == here {
			return "", err
		}
	}
	return path, nil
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
		return errors.New("Choose separate folders for the app and backups")
	}
	home, _ := os.UserHomeDir()
	for _, path := range []string{location, o.output} {
		if _, err = guardedDestination(path, filepath.Join(home, ".codex")); err != nil {
			return err
		}
		for _, src := range []string{o.previous.Root, o.previous.Project, o.previous.Earlier} {
			if src != "" && within(path, src) {
				return errors.New("Choose a destination outside your source and earlier backup folders")
			}
		}
	}
	if _, err = os.Lstat(location); !os.IsNotExist(err) {
		return fmt.Errorf("This version folder already exists or is unavailable. Choose another location or open the installed app in %s", location)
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
	if !bytes.HasPrefix(result[applicationFile], []byte("MZ")) || len(result["MANUAL.txt"]) == 0 || len(result["LICENSE"]) == 0 {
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
	dest := o.destination()
	if err = safeMkdir(o.output); err != nil {
		return "", err
	}
	probe, err := os.CreateTemp(o.output, ".revive-write-test-*")
	if err != nil {
		return "", fmt.Errorf("Cannot write backups to that drive. %w", err)
	}
	err = probe.Close()
	if err != nil {
		return "", err
	}
	if err = os.Remove(probe.Name()); err != nil {
		return "", err
	}
	if err = safeMkdir(filepath.Dir(dest)); err != nil {
		return "", err
	}
	temp, err := os.MkdirTemp(filepath.Dir(dest), ".setup-")
	if err != nil {
		return "", err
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
