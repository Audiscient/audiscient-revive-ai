//go:build windows

package main

import (
	_ "embed"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf16"
)

//go:embed MANUAL.txt
var manualText string

var manualTargets = [...]int{
	modeChecks, modeRepair, modeRecovery, modeChats, modeProject, modeSettings,
	modeRepair, modeChats, modeDeep, modeSessions, modeRecovery, modeChecks, modeHelp,
}

type guideTopic struct {
	name, title, body string
	target            int
}

var guideTopics = readGuide()

func readGuide() []guideTopic {
	raw := strings.TrimSpace(strings.ReplaceAll(manualText, "\r\n", "\n"))
	sections := strings.Split(strings.TrimPrefix(raw, "## "), "\n## ")
	if len(sections) != len(manualTargets) {
		panic("Manual topic count does not match its destinations")
	}
	topics := make([]guideTopic, 0, len(sections))
	for i, section := range sections {
		head, content, _ := strings.Cut(section, "\n")
		name, title, ok := strings.Cut(head, " | ")
		if !ok || strings.TrimSpace(content) == "" {
			panic("Invalid manual topic")
		}
		topics = append(topics, guideTopic{name, title, strings.TrimSpace(content), manualTargets[i]})
	}
	return topics
}
func focusGuideSearch() {
	h := ui.controls[idSearchHelp]
	setFocus.Call(h)
	sendMessage.Call(h, 0xb1, 0, ^uintptr(0))
}

// Match whole Unicode strings. Win32 edit controls count UTF-16 units and
// CRLF pairs. Keep the cursor in byte offsets only until a match is found.
func findInGuide() {
	q := strings.TrimSpace(textOf(ui.controls[idSearchHelp]))
	if q == "" {
		focusGuideSearch()
		status("Type a word or phrase, then press Enter.")
		return
	}
	if q != ui.helpQuery {
		ui.helpQuery, ui.helpOffset = q, 0
	}
	expr := regexp.MustCompile("(?i)" + regexp.QuoteMeta(q))
	for step := 0; step <= len(guideTopics); step++ {
		i := (ui.helpTopic + step) % len(guideTopics)
		g := guideTopics[i]
		content := strings.ReplaceAll(guideBody(g), "\n", "\r\n")
		start := 0
		if step == 0 {
			start = min(ui.helpOffset, len(content))
		}
		match := expr.FindStringIndex(content[start:])
		if match != nil {
			lo, hi := start+match[0], start+match[1]
			ui.helpTopic, ui.helpOffset = i, hi
			showTopic()
			h := ui.labels["pageBody"]
			setFocus.Call(h)
			a := len(utf16.Encode([]rune(content[:lo])))
			b := a + len(utf16.Encode([]rune(content[lo:hi])))
			sendMessage.Call(h, 0xb1, uintptr(a), uintptr(b))
			sendMessage.Call(h, 0xb7, 0, 0)
		} else if start == 0 && expr.MatchString(g.name+" "+g.title) {
			ui.helpTopic, ui.helpOffset = i, len(content)
			showTopic()
			setFocus.Call(ui.controls[idHelpFirst+i])
		} else {
			continue
		}
		status(fmt.Sprintf("Found in %s   •   F3 finds the next match. Ctrl+F starts a new search.", g.name))
		return
	}
	focusGuideSearch()
	status("No match in the manual. Try a shorter phrase.")
}
