//go:build windows

package main

import (
	"context"
	"strings"
	"time"
)

const (
	idSendCodex = 330 + iota
	idOpenChat
	idCopyPrompt
	idCopySample
	idShowSample
	idAskBack
	idAskStop
	idSeeRequest
	idCopyAnswer
	idSampleToggle
)

const directActionName = "Codex analysis"

type questionView struct {
	counts, masked                reviewDraft
	draft                         reviewDraft
	source, path, message, answer string
	result                        bool
	back, row                     int
}

func makeQuestionControls() {
	label("pageAskTitle", "", ui.titleFont, false)
	label("pageAskHint", "", ui.baseFont, true)
	label("pageAskStatus", "", ui.baseFont, false)
	label("pageAskInfo", "", ui.baseFont, true)
	ui.labels["pageAskBody"] = control("EDIT", "", 0, esMultiline|esReadOnly|esAutoVscroll|wsVscroll|wsTabstop, 0, ui.baseFont)
	for i, s := range []string{"Send to Codex", "Open ChatGPT", "Copy prompt", "Copy file", "Show file", "Back", "Stop", "View request", "Copy answer", "Add masked sample"} {
		button(idSendCodex+i, s)
	}
}

func openAnalysis(r fileReview, sample bool, row int) string {
	back := ui.mode
	if back == modeAsk {
		back = ui.ask.back
	}
	counts, masked := prepareDraft(r, false), prepareDraft(r, true)
	d := counts
	if sample {
		d = masked
	}
	ui.ask = questionView{draft: d, counts: counts, masked: masked, source: r.source, back: back, row: row, message: "Counts only. Review the request below. Nothing has been sent."}
	if d.filename != "" {
		ui.ask.message = "Masked diagnostic    /    " + d.filename + "    /    Your original stays local."
	}
	if ui.mode != modeAsk {
		switchMode(modeAsk)
	}
	updateQuestion()
	layout()
	setFocus.Call(ui.labels["pageAskBody"])
	return "Choose where to send this diagnostic or go back to cancel."
}
func updateQuestion() {
	a := &ui.ask
	title := "Review your request"
	content := a.draft.text
	hint := "Send to Codex uses your signed-in CLI and may count toward usage. Its answer appears here."
	extra := "Open ChatGPT prepares a draft. Click an empty message box. Check the prompt and press Send there."
	if a.draft.filename != "" {
		hint = "Send to Codex submits this prompt and the masked sample as text through your signed-in CLI. Usage limits may apply."
		extra = "Open ChatGPT tries the prompt first, then a separate .txt copy of this preview. The file may upload on attachment. Review and send in the chat."
	}
	if a.result {
		title = "Codex reply"
		content = a.answer
		hint = "Check this interpretation against the local evidence before making a change."
		extra = "Recovery has not applied any of this advice. View request shows the exact text submitted."
	}
	setText(ui.labels["pageAskTitle"], title)
	setText(ui.labels["pageAskHint"], hint)
	setText(ui.labels["pageAskInfo"], extra)
	setText(ui.labels["pageAskStatus"], a.message)
	body := ui.labels["pageAskBody"]
	if textOf(body) != content {
		setText(body, content)
		sendMessage.Call(body, 0xb1, 0, 0)
		sendMessage.Call(body, 0xb7, 0, 0)
	}
}
func questionStatus(s string) {
	ui.ask.message = s
	setText(ui.labels["pageAskStatus"], s)
	status(s)
}
func layoutQuestion(w, h int) {
	a := &ui.ask
	l := func(k string, x, y, ww, hh int) {
		hw := ui.labels[k]
		visible(hw, true)
		move(hw, x, y, ww, hh)
	}
	c := func(id int, x, y, ww int, show bool) {
		hw := ui.controls[id]
		visible(hw, show)
		setEnabled(id, show && (!ui.busy || id == idAskStop))
		if show {
			move(hw, x, y, ww, 36)
		}
	}
	l("pageAskTitle", 22, 88, w-396, 39)
	l("pageAskHint", 22, 131, w-44, 43)
	l("pageAskBody", 22, 179, w-44, h-399)
	l("pageAskStatus", 22, h-208, w-44, 47)
	l("pageAskInfo", 22, h-156, w-44, 49)
	y := h - 91
	c(idAskBack, w-136, 87, 114, !ui.busy)
	c(idAskStop, w-136, 87, 114, ui.busy && ui.cancelSalvage != nil)
	sample := a.draft.filename != ""
	c(idSampleToggle, w-348, 87, 202, !ui.busy && !a.result && a.answer == "" && a.masked.filename != "")
	setText(ui.controls[idSampleToggle], map[bool]string{true: "Remove sample", false: "Add masked sample"}[sample])
	c(idSendCodex, 22, y, 178, !a.result && a.answer == "")
	c(idOpenChat, 210, y, 173, !a.result)
	c(idCopyPrompt, w-422, y, 144, !a.result)
	c(idCopySample, w-269, y, 120, !a.result && sample)
	c(idShowSample, w-140, y, 118, !a.result && sample)
	c(idCopyAnswer, 22, y, 172, a.result)
	c(idSeeRequest, 22, y, 178, !a.result && a.answer != "")
	if a.result {
		c(idSeeRequest, 206, y, 160, true)
	}
	setText(ui.controls[idSeeRequest], map[bool]string{true: "View request", false: "View reply"}[a.result])
}

func (a *questionView) attachment() bool {
	if a.draft.filename == "" {
		return false
	}
	if a.path != "" {
		return a.draft.matches(a.path)
	}
	p, e := a.draft.save(textOf(ui.controls[idOut]), textOf(ui.controls[idRoot]), a.source)
	if e != nil || !a.draft.matches(p) {
		return false
	}
	a.path = p
	ui.lastChatSample = p
	return true
}
func questionCommand(id, code int) bool {
	if id < idSendCodex || id > idSampleToggle {
		return false
	}
	if ui.mode != modeAsk || code != 0 {
		return true
	}
	a := &ui.ask
	if id == idAskStop && ui.busy && ui.cancelSalvage != nil {
		ui.cancelSalvage()
		questionStatus("Stopping. This cannot retract a request already sent.")
		return true
	}
	if ui.busy || a.draft.text == "" {
		return true
	}
	switch id {
	case idSampleToggle:
		if a.answer != "" || a.result || a.masked.filename == "" {
			return true
		}
		a.path = ""
		if a.draft.filename == "" {
			a.draft = a.masked
			a.message = "Masked sample included. Check the excerpt for identifying details before sending."
		} else {
			a.draft = a.counts
			a.message = "Counts only. No attachment. Nothing has been sent."
		}
		updateQuestion()
		layout()
	case idAskBack:
		switchMode(a.back)
	case idSeeRequest:
		if a.answer != "" {
			a.result = !a.result
			updateQuestion()
			layout()
		}
	case idSendCodex:
		if a.answer != "" || a.result {
			return true
		}
		d := a.draft
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		ui.cancelSalvage = cancel
		questionStatus("Checking the local Codex CLI and requesting an answer…")
		begin("Waiting for Codex. Stop ends the wait.")
		layout()
		go func() {
			result := submitToCodex(ctx, d)
			emit(event{kind: "workflow", workflow: &workflowResult{action: directActionName, assistant: result}})
		}()
	case idOpenChat:
		if !a.result {
			openChatDraft()
		}
	case idCopyPrompt, idCopyAnswer:
		d := a.draft
		if id == idCopyAnswer {
			d = reviewDraft{text: a.answer}
		}
		if _, err := publishChatPart(d, "", promptPart, 0); err != nil {
			questionStatus("Clipboard unavailable. Select the text above and copy it manually.")
		} else if id == idCopyAnswer {
			questionStatus("Reply copied.")
		} else {
			questionStatus("Prompt copied with all reviewed details. Paste it in the intended chat with Ctrl+V.")
		}
	case idCopySample, idShowSample:
		if !a.attachment() {
			questionStatus("Cannot verify the .txt copy. Use Copy prompt for the same details, or choose another Save copies in folder.")
			return true
		}
		if id == idShowSample {
			if e := revealCheckedFile(a.path); e != nil {
				questionStatus("Could not open Explorer. Use Copy file.")
			} else {
				questionStatus("Drag the selected .txt file into your chat or use the attach button.")
			}
		} else if _, err := publishChatPart(a.draft, a.path, filePart, 0); err != nil {
			questionStatus("File copy failed. Use Show file to attach it manually.")
		} else {
			questionStatus("File copied. Paste into the chat with Ctrl+V. If no attachment appears, use Show file.")
		}
	}
	return true
}

var submitToCodex = sendDiagnostic

func openChatDraft() {
	a := &ui.ask
	d := a.draft
	path := ""
	if a.attachment() {
		path = a.path
	}
	seq, err := publishChatPart(d, "", promptPart, 0)
	if err != nil {
		questionStatus("Clipboard busy. Try Copy prompt, or select the text above and copy it manually.")
		return
	}
	app, e := desktopOrWeb(chatDisplayName, activateChat, launchChatWeb)
	if e != nil {
		questionStatus("Could not open ChatGPT. The full prompt is on your clipboard. Open a chat and press Ctrl+V.")
		return
	}
	if app.family == "" {
		message := "Website opened. Press Ctrl+V to paste the full prompt."
		if path != "" {
			message += " Then use Copy file or Show file for the optional .txt attachment."
		}
		questionStatus(message)
		return
	}
	owner := ui.hwnd
	ctx, cancel := context.WithTimeout(context.Background(), 35*time.Second)
	ui.cancelSalvage = cancel
	questionStatus("Click the empty message box in " + app.label + ". Waiting up to 35 seconds. Review before sending.")
	begin("Waiting for a verified message box. Stop cancels the paste.")
	layout()
	go func() {
		result := tryDesktopPaste(ctx, owner, app, seq, d, path)
		if ctx.Err() == context.Canceled {
			result = "Stopped. Check the message box before trying again."
		}
		if path == "" && d.filename != "" && !strings.HasPrefix(result, "Stopped") {
			result += " File unavailable. The prompt includes all reviewed details."
		}
		emit(event{kind: "workflow", workflow: &workflowResult{action: pasteAction, assistant: assistantResult{status: result}}})
	}()
}
