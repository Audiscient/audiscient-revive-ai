//go:build windows

package main

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"
	"unsafe"
)

const (
	idModeChats = 180 + iota
	idChatQuery
	idChatArchived
	idChatFind
	idChatList
	idChatPrev
	idChatNext
	idChatDeep
	idChatNotes
	idGPTSelect
	idChatIssues
	idShowRollout
	idChatLast = idShowRollout
)

type chatView struct {
	issuesOnly bool
	order      []int
	issueCount int
	data       ChatResults
	page       int
	rendering  bool
	exporting  bool
}

func makeChatControls() {
	label("chatPrompt", "Words or phrase", ui.baseFont, false)
	label("chatHint", "Leave the search blank to list all chats. Save a transcript as text, HTML and JSON.", ui.baseFont, true)
	label("chatSummary", "", ui.sectionFont, false)
	edit(idChatQuery, "")
	control("BUTTON", "Include archive", idChatArchived, bsAutoCheckbox|wsTabstop, 0, ui.baseFont)
	sendMessage.Call(ui.controls[idChatArchived], 0xf1, 1, 0)
	button(idChatFind, "Search chats")
	button(idChatPrev, "Previous")
	button(idChatNext, "Next")
	button(idChatDeep, "Recover text and code")
	button(idGPTSelect, "Open ChatGPT export…")
	button(idChatNotes, "Search notes")
	button(idShowRollout, "Show rollout")
	button(idChatIssues, "Only issues")
	list := control("SysListView32", "", idChatList, wsTabstop|wsBorder|1|4|8, 0, ui.baseFont)
	sendMessage.Call(list, lvmSetExtended, 0, 0x20|0x10000)
	themeList(list)
	for i, c := range []string{"Location", "Conversation", "Modified (local)", "Messages", "Hits", "File check"} {
		col := lvcol{Mask: 1 | 2 | 4 | 8, Cx: 100, Text: u16(c), SubItem: int32(i)}
		sendMessage.Call(list, lvmInsertColumn, uintptr(i), uintptr(unsafe.Pointer(&col)))
	}
}

func layoutChats(w, h int) {
	m, right := 22, w-22
	show := map[int]bool{}
	for _, id := range []int{idModeSessions, idModeDeep, idModeProject, idModeChats, idRoot, idBrowseRoot, idOut, idBrowseOut, idSalvageStart, idSalvageReport, idSalvageFolder, idSalvageCancel} {
		show[id] = true
	}
	for id, hw := range ui.controls {
		visible(hw, show[id] || id >= idChatQuery && id <= idChatLast)
	}
	for k, hw := range ui.labels {
		visible(hw, k == "title" || k == "subtitle" || k == "root" || k == "out" || k == "detailLabel" || k == "detail" || k == "status" || k == "chatPrompt" || k == "chatHint" || k == "chatSummary")
	}
	layoutModeHeader(w)
	visible(ui.controls[idBackChats], true)
	c := func(id, x, y, width, height int) { move(ui.controls[id], x, y, width, height) }
	l := func(k string, x, y, width, height int) { move(ui.labels[k], x, y, width, height) }
	l("root", m, 86, 184, 23)
	c(idRoot, 210, 82, w-391, 29)
	c(idBrowseRoot, right-150, 82, 150, 29)
	l("out", m, 123, 184, 23)
	c(idOut, 210, 119, w-391, 29)
	c(idBrowseOut, right-150, 119, 150, 29)
	l("chatHint", m, 166, w-260, 25)
	c(idGPTSelect, right-206, 159, 206, 31)
	l("chatPrompt", m, 206, 175, 22)
	c(idChatQuery, 210, 201, w-551, 31)
	c(idChatArchived, right-309, 202, 154, 30)
	c(idChatFind, right-150, 200, 150, 33)
	summaryWidth := w - 44
	if !ui.gptView {
		summaryWidth -= 174
	}
	l("chatSummary", m, 251, summaryWidth, 26)
	c(idChatIssues, right-162, 246, 162, 31)
	listHeight := max(90, (h-410)/2)
	c(idChatList, m, 283, w-44, listHeight)
	for i, width := range []int{95, max(130, w-44-95-158-88-55-132-56), 158, 88, 55, 132} {
		sendMessage.Call(ui.controls[idChatList], lvmSetColumnWidth, uintptr(i), px(width))
	}
	y := 291 + listHeight
	c(idChatPrev, m, y, 83, 29)
	c(idChatNext, m+90, y, 70, 29)
	c(idChatNotes, m+166, y, 116, 29)
	c(idShowRollout, right-544, y, 141, 29)
	c(idChatDeep, right-205, y, 205, 29)
	c(idBackChats, right-395, y, 182, 29)
	setText(ui.labels["detailLabel"], "Conversation preview")
	l("detailLabel", m, y+42, w-44, 25)
	l("detail", m, y+70, w-44, h-y-151)
	c(idSalvageStart, m, h-69, w-44-475, 36)
	c(idSalvageCancel, right-469, h-69, 110, 36)
	c(idSalvageReport, right-353, h-69, 175, 36)
	c(idSalvageFolder, right-172, h-69, 172, 36)
	layoutFooter(w, h-23, 21)
	refreshChats()
}

func chatSelected() *ChatHit {
	v := &ui.chats
	n, _, _ := sendMessage.Call(ui.controls[idChatList], lvmGetNext, ^uintptr(0), 2)
	index := int(int32(n))
	if index < 0 || index >= resultsPageSize {
		return nil
	}
	index += v.page * resultsPageSize
	if index >= len(v.order) {
		return nil
	}
	index = v.order[index]
	if index < 0 || index >= len(v.data.Rows) {
		return nil
	}
	if ui.gptView {
		if ui.gpt == nil || ui.chats.data.Root != ui.gpt.Chats.Root {
			return nil
		}
		return &v.data.Rows[index]
	}
	if root, e := canonical(textOf(ui.controls[idRoot])); e != nil || rootKey(root) != rootKey(v.data.Root) {
		return nil
	}
	return &v.data.Rows[index]
}
func chatSaved(h *ChatHit) (SalvageResult, bool) {
	r, ok := ui.salvageResults[modeChats]
	return r, ok && h != nil && h.SHA256 != "" && h.SHA256 == r.SourceSHA256 && filepath.Join(ui.chats.data.Root, h.Relative) == r.Source
}
func refreshChats() {
	if ui.chats.rendering {
		return
	}
	free := !ui.busy
	setEnabled(idBackChats, free && textOf(ui.controls[idRoot]) != "" && textOf(ui.controls[idOut]) != "")
	for _, id := range []int{idChatQuery, idChatArchived, idChatList} {
		setEnabled(id, free)
	}
	setEnabled(idChatFind, free && strings.TrimSpace(textOf(ui.controls[idRoot])) != "")
	setEnabled(idChatNotes, free && len(ui.chats.data.Notes) > 0)
	setEnabled(idChatPrev, free && ui.chats.page > 0)
	setEnabled(idChatNext, free && (ui.chats.page+1)*resultsPageSize < len(ui.chats.order))
	visible(ui.controls[idChatNext], len(ui.chats.order) > resultsPageSize)
	visible(ui.controls[idChatPrev], len(ui.chats.order) > resultsPageSize)
	visible(ui.controls[idChatNotes], len(ui.chats.data.Notes) > 0)
	visible(ui.controls[idSalvageCancel], ui.cancelSalvage != nil)
	setText(ui.controls[idSalvageCancel], "Cancel")
	setEnabled(idSalvageCancel, ui.cancelSalvage != nil)
	h := chatSelected()
	setEnabled(idChatDeep, free && h != nil && h.Relative != "")
	visible(ui.controls[idChatIssues], !ui.gptView)
	visible(ui.controls[idShowRollout], !ui.gptView)
	setEnabled(idShowRollout, free && !ui.gptView && h != nil && classify(h.Relative) == "ROLLOUT")
	setEnabled(idChatIssues, free && !ui.gptView && (ui.chats.issueCount > 0 || ui.chats.issuesOnly))
	filterLabel := fmt.Sprintf("Only issues (%d)", ui.chats.issueCount)
	if ui.chats.issuesOnly {
		filterLabel = "Show all chats"
	}
	setText(ui.controls[idChatIssues], filterLabel)
	setText(ui.controls[idSalvageStart], "Save transcript")
	setText(ui.controls[idSalvageReport], "Read transcript")
	setEnabled(idSalvageStart, free && h != nil && h.Messages > 0 && h.SHA256 != "" && strings.TrimSpace(textOf(ui.controls[idOut])) != "")
	_, saved := chatSaved(h)
	setEnabled(idSalvageReport, free && saved)
	setEnabled(idSalvageFolder, free && saved)
	visible(ui.controls[idSalvageReport], saved)
	visible(ui.controls[idSalvageFolder], saved)
	summary := "Ready   /   Local Codex sessions and backups"
	v := &ui.chats
	if v.data.Root != "" {
		summary = v.data.summaryFor(v.issuesOnly)
		pages := (len(v.order) + resultsPageSize - 1) / resultsPageSize
		if pages > 1 {
			summary += fmt.Sprintf("   /   Page %d of %d", v.page+1, pages)
		}
	}
	if ui.cancelSalvage != nil {
		if v.exporting {
			summary = "Checking and saving this transcript…"
		} else {
			summary = "Searching local files…"
		}
	}
	setEnabled(idGPTSelect, free)
	setText(ui.controls[idGPTSelect], "Open ChatGPT export…")
	if ui.gpt != nil {
		setText(ui.controls[idGPTSelect], "View ChatGPT chats")
	}
	visible(ui.controls[idChatDeep], !ui.gptView)
	visible(ui.controls[idBackChats], !ui.gptView)
	setText(ui.labels["chatHint"], "Search checks local rollouts. Leave the box empty to check all chats.")
	if ui.gptView && ui.gpt != nil {
		setText(ui.controls[idGPTSelect], "Back to Codex chats")
		setText(ui.labels["chatHint"], "Search saved ChatGPT transcripts. Use File to open another export.")
		setText(ui.controls[idSalvageStart], "Open saved transcript")
		setEnabled(idSalvageStart, free && h != nil)
		visible(ui.controls[idSalvageFolder], true)
		setEnabled(idSalvageFolder, free)
		setEnabled(idChatFind, free)
		summary = fmt.Sprintf("ChatGPT     Shown  %d      Partial  %d      Skipped  %d", len(v.data.Rows), v.data.Partial, v.data.Skipped)
		if ui.busy {
			summary = "Reading ChatGPT conversations…"
		}
	}
	setText(ui.labels["chatSummary"], summary)
}

func chatDetails() {
	if ui.chats.rendering {
		return
	}
	v := &ui.chats
	h := chatSelected()
	var b strings.Builder
	if h == nil {
		if ui.gptView {
			b.WriteString("Search the recovered transcripts. Open a saved text file to read it or attach it to a new ChatGPT chat for reference.")
		} else if v.data.Root == "" {
			b.WriteString("Choose a Codex data folder or a backup containing sessions or archived_sessions. Type a phrase you remember and click Search chats.\r\n\r\nThis search stays on your computer. It cannot retrieve a deleted cloud chat. No transcript is saved until you choose Save transcript.")
		} else if len(v.data.Rows) == 0 {
			b.WriteString("No matching local sessions. Try fewer words or leave the search box blank. Check Search notes for skipped files.")
		} else {
			b.WriteString("Select a conversation to see where it came from and preview a matching message.")
		}
	} else {
		if !ui.gptView && h.Health != "" {
			fmt.Fprintf(&b, "%s    /    %s\r\nRollout    %s\r\n", h.Health, h.Evidence, h.Relative)
		}
		fmt.Fprintf(&b, "%s\r\n%s\r\n", h.Title, h.Snippet)
		if h.Issue != "" {
			fmt.Fprintf(&b, "Read details    %s\r\n", h.Issue)
		}
		if h.Messages == 0 {
			b.WriteString("No supported messages. Inspect this file in File > Extract readable text.\r\n")
		}
		if h.Project != "" {
			fmt.Fprintf(&b, "Project: %s\r\n", h.Project)
		}
		if h.ID != "" {
			fmt.Fprintf(&b, "Session: %s\r\n", h.ID)
		}
		fmt.Fprintf(&b, "Source: %s\r\n", filepath.Join(v.data.Root, h.Relative))
		if r, saved := chatSaved(h); saved {
			fmt.Fprintf(&b, "Saved: %s\r\n", r.Folder)
		}
	}
	if msg := ui.salvageMessages[modeChats]; msg != "" {
		fmt.Fprintf(&b, "\r\n%s", msg)
	}
	setText(ui.labels["detail"], b.String())
}

func clearChats() {
	ui.chats = chatView{rendering: true}
	sendMessage.Call(ui.controls[idChatList], lvmDeleteAll, 0, 0)
	ui.chats.rendering = false
	delete(ui.salvageResults, modeChats)
	delete(ui.salvageMessages, modeChats)
}

// Keep page, preview, export and Explorer on the same physical row.
func (v *chatView) indexRows(gpt bool) {
	v.order = v.order[:0]
	v.issueCount = 0
	if gpt {
		v.issuesOnly = false
	}
	for i, h := range v.data.Rows {
		if h.needsChatReview() {
			v.issueCount++
		} else if v.issuesOnly {
			continue
		}
		v.order = append(v.order, i)
	}
	if v.page*resultsPageSize >= len(v.order) {
		v.page = 0
	}
}

var revealRollout = revealCheckedFile

func showChatRollout() {
	if ui.busy || ui.gptView {
		return
	}
	a, ok := selectedInfo(idChatList)
	if !ok || !a.chat || !filepath.IsLocal(a.rel) || filepath.Clean(a.rel) != a.rel || strings.ContainsAny(a.rel, "\x00:") || classify(a.rel) != "ROLLOUT" {
		status("Choose a local Codex chat. Search again if you changed the folder.")
		return
	}
	if _, err := safeExisting(a.path, false); err != nil {
		status("This rollout is missing or unsafe to open. Search chats again.")
		return
	}
	if err := revealRollout(a.path); err != nil {
		status("Could not show this rollout in Explorer. " + err.Error())
		return
	}
	status("Selected in Explorer   /   " + a.rel)
}

func renderChats() {
	v := &ui.chats
	v.rendering = true
	list := ui.controls[idChatList]
	sendMessage.Call(list, wmSetRedraw, 0, 0)
	sendMessage.Call(list, lvmDeleteAll, 0, 0)
	v.indexRows(ui.gptView)
	start := v.page * resultsPageSize
	end := min(len(v.order), start+resultsPageSize)
	for i := start; i < end; i++ {
		h := v.data.Rows[v.order[i]]
		state := "Text found"
		if !ui.gptView && h.Health != "" {
			state = h.Health
		} else if h.SHA256 == "" {
			state = "Skipped"
		} else if h.Issue != "" {
			state = "Partial"
		} else if h.Messages == 0 {
			state = "No messages"
		}
		date := h.Modified
		if t, e := time.Parse(time.RFC3339Nano, date); e == nil {
			date = t.Local().Format("2006-01-02 15:04")
		}
		values := []string{h.Source, h.Title, date, fmt.Sprint(h.Messages), fmt.Sprint(h.Matches), state}
		for col, val := range values {
			item := lvitem{Mask: 1, Item: int32(i - start), SubItem: int32(col), Text: u16(val)}
			if col == 0 {
				sendMessage.Call(list, lvmInsertItem, 0, uintptr(unsafe.Pointer(&item)))
			} else {
				sendMessage.Call(list, lvmSetItemText, uintptr(i-start), uintptr(unsafe.Pointer(&item)))
			}
		}
	}
	if end > start {
		item := lvitem{State: 3, StateMask: 3}
		sendMessage.Call(list, lvmSetItemState, 0, uintptr(unsafe.Pointer(&item)))
	}
	sendMessage.Call(list, wmSetRedraw, 1, 0)
	invalidateRect.Call(list, 0, 1)
	v.rendering = false
	detail()
}

func chatCommand(id, code int) bool {
	if id == idSalvageCancel && code == 0 && ui.cancelSalvage != nil {
		ui.cancelSalvage()
		status("Cancel requested. Waiting for the current read to stop.")
		return true
	}
	if ui.gptView && id == idSalvageFolder && code == 0 && !ui.busy && ui.gpt != nil {
		showEasyFolder(ui.gpt.Chats.Root)
		return true
	}
	if id != idSalvageStart && (id < idChatQuery || id > idChatLast) {
		return false
	}
	if ui.busy {
		return true
	}
	if (id == idChatQuery && code == 0x300) || (id == idChatArchived && code == 0) {
		clearChats()
		detail()
		status("Search criteria changed. Choose Search chats to refresh.")
		return true
	}
	if code != 0 {
		return true
	}
	switch id {
	case idChatIssues:
		if !ui.gptView && (ui.chats.issueCount > 0 || ui.chats.issuesOnly) {
			ui.chats.issuesOnly = !ui.chats.issuesOnly
			ui.chats.page = 0
			renderChats()
			if ui.chats.issuesOnly {
				status("Showing damaged chats and uncertain checks. Select a chat to see the evidence.")
			} else {
				status("Showing all matching chats.")
			}
		}
	case idShowRollout:
		showChatRollout()
	case idGPTSelect:
		if ui.gpt == nil {
			chooseGPT()
		} else {
			showGPT(!ui.gptView)
		}
	case idChatPrev, idChatNext:
		if id == idChatPrev && ui.chats.page > 0 {
			ui.chats.page--
		}
		if id == idChatNext && (ui.chats.page+1)*resultsPageSize < len(ui.chats.order) {
			ui.chats.page++
		}
		renderChats()
	case idChatNotes:
		notes := ui.chats.data.Notes
		if len(notes) > 0 {
			notify("Search notes", strings.Join(notes[:min(len(notes), 8)], "\n\n")+"\n\nShowing up to eight notices. A partial search may miss messages.", 0x40)
		}
	case idChatDeep:
		if h := chatSelected(); h != nil {
			ui.deepRoot, ui.deepRelative = ui.chats.data.Root, h.Relative
			switchMode(modeDeep)
		}
	case idChatFind:
		root, query := textOf(ui.controls[idRoot]), textOf(ui.controls[idChatQuery])
		archive, _, _ := sendMessage.Call(ui.controls[idChatArchived], 0xf0, 0, 0)
		clearChats()
		ctx, cancel := context.WithCancel(context.Background())
		ui.cancelSalvage = cancel
		begin("Searching session files without saving anything…")
		setText(ui.labels["detail"], "Searching… You can cancel at any time.")
		if ui.gptView && ui.gpt != nil {
			g := ui.gpt
			go func() { r, e := g.search(ctx, query, archive == 1); emit(event{kind: "chat-search", chats: r, err: e}) }()
			return true
		}
		go func() {
			r, e := findChats(ctx, root, query, archive == 1, progress())
			emit(event{kind: "chat-search", chats: r, err: e})
		}()
	case idSalvageStart:
		h := chatSelected()
		if h == nil || h.SHA256 == "" || h.Messages == 0 {
			return true
		}
		if ui.gptView {
			openGPTTranscript(h)
			return true
		}
		root, rel, out, digest := ui.chats.data.Root, h.Relative, textOf(ui.controls[idOut]), h.SHA256
		if notify("Save local transcript?", fmt.Sprintf("Save all %d recognized messages from this session as HTML, text and JSON? The transcript can contain sensitive information.\n\n%s\n\nDestination folder\n%s\n\nThe session will stay unchanged.", h.Messages, rel, out), 0x24|0x100) != 6 {
			return true
		}
		ctx, cancel := context.WithCancel(context.Background())
		ui.cancelSalvage = cancel
		ui.chats.exporting = true
		delete(ui.salvageResults, modeChats)
		begin("Verifying the selected source before export…")
		go func() {
			r, e := exportTranscript(ctx, root, rel, out, digest, progress())
			emit(event{kind: "chat-export", salvage: r, err: e})
		}()
	}
	return true
}

func finishChatAction(e event) {
	if ui.cancelSalvage != nil {
		ui.cancelSalvage()
		ui.cancelSalvage = nil
	}
	ui.busy = false
	ui.chats.exporting = false
	if e.err != nil {
		msg := "Stopped. " + e.err.Error()
		if errors.Is(e.err, context.Canceled) {
			msg = "Canceled. Original sessions are unchanged."
		}
		ui.salvageMessages[modeChats] = msg
		detail()
		status(msg)
		return
	}
	if e.kind == "chat-search" {
		ui.chats.data = e.chats
		renderChats()
		if ui.gptView {
			status("ChatGPT search complete. Choose a saved transcript to read it.")
			return
		}
		if !e.chats.Complete {
			status("Partial search. Open Search notes for details about skipped records or files.")
		} else {
			status("Search complete. Select a chat for details or right-click to show its rollout in Explorer.")
		}
		return
	}
	ui.salvageResults[modeChats] = e.salvage
	ui.lastFolder = e.salvage.Folder
	delete(ui.salvageMessages, modeChats)
	detail()
	if !e.salvage.Complete {
		status("Partial transcript saved. Open it to review the gaps.")
	} else {
		status("Transcript saved. Choose Read transcript to open the local reading copy.")
	}
	setFocus.Call(ui.controls[idSalvageReport])
}
