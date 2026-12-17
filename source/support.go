package main

import (
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

const (
	developerCredit = "Developed by Brandon Belong"
	fundingLimit    = 1024
)

// A deliberately small subset of GitHub's FUNDING.yml. Never treat a field
// as a URL, command, path, template, or a piece of user-supplied markup.
type supportProfile struct {
	provider string
	handle   string
}

var gitSponsorName = regexp.MustCompile("^[a-zA-Z0-9]([a-zA-Z0-9-]{0,37}[a-zA-Z0-9])?$")
var koFiName = regexp.MustCompile("^[a-zA-Z0-9][a-zA-Z0-9_-]{0,38}$")

func (p supportProfile) destination() (provider, link string) {
	switch strings.ToLower(p.handle) {
	case "username", "your-username", "your_username", "your-handle", "your_handle", "yourname", "example", "replace-me", "null", "true", "false", "on", "off", "yes", "no":
		return "", ""
	}
	switch p.provider {
	case "github":
		if gitSponsorName.MatchString(p.handle) && !strings.Contains(p.handle, "--") {
			return "GitHub Sponsors", "https://github.com/sponsors/" + p.handle
		}
	case "ko_fi":
		if koFiName.MatchString(p.handle) {
			return "Ko-fi", "https://ko-fi.com/" + p.handle
		}
	}
	return "", ""
}

func parseSupportProfile(data []byte) supportProfile {
	var result supportProfile
	if len(data) > fundingLimit {
		return result
	}
	for _, row := range strings.Split(strings.TrimPrefix(string(data), "\ufeff"), "\n") {
		line := strings.Trim(row, " \t\r")
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, name, ok := strings.Cut(line, ": ")
		if !ok || result.provider != "" {
			return supportProfile{}
		}
		name = strings.Trim(name, " ")
		if len(name) >= 2 && (name[0] == '"' || name[0] == '\'') && name[len(name)-1] == name[0] {
			name = name[1 : len(name)-1]
		}
		result = supportProfile{key, name}
		if _, link := result.destination(); link == "" {
			return supportProfile{}
		}
	}
	return result
}

// Read once from the application folder. Never look in the current directory,
// a selected project, the Codex profile or a user's recovery data.
func loadSupportProfile(appDir string) supportProfile {
	if !filepath.IsAbs(appDir) || strings.HasPrefix(appDir, "\\\\") {
		return supportProfile{}
	}
	name := filepath.Join(appDir, ".github", "FUNDING.yml")
	st, err := safeExisting(name, false)
	if err != nil || st.Size() <= 0 || st.Size() > fundingLimit {
		return supportProfile{}
	}
	f, err := os.Open(name)
	if err != nil {
		return supportProfile{}
	}
	defer f.Close()
	current, err := f.Stat()
	if err != nil || !current.Mode().IsRegular() || !os.SameFile(st, current) {
		return supportProfile{}
	}
	data, err := io.ReadAll(io.LimitReader(f, fundingLimit+1))
	if err != nil || int64(len(data)) != st.Size() {
		return supportProfile{}
	}
	return parseSupportProfile(data)
}

// The caller must ask to open the full external address, with "No" as the
// default. No filename, report, device ID or diagnostic text goes into it.
func (p supportProfile) visit(ask func(string) bool, open func(string) bool) bool {
	provider, link := p.destination()
	if link == "" || !ask("Open this "+provider+" page in your browser?\n\n"+link+
		"\n\nCheck the account name before continuing. Support is optional. Every recovery feature stays free.\n\nOnly the public address goes to the browser. No recovery data is attached.") {
		return false
	}
	return open(link)
}
