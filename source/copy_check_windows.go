//go:build windows

package main

import (
	"errors"
	"path/filepath"
	"strings"
)

const checkCopyAction = "Verify copy"

func verifySavedRepair(c copyResult, r copyRecord) error {
	name, kind, codec := r.Input.format()
	if r.State != readyState || name != r.Name || kind != r.Kind || r.NewHash == "" || !strings.HasPrefix(filepath.Base(c.Folder), "CodexRecovery-Copies-") {
		return errors.New("Choose a repaired file")
	}
	raw, e := readBoundedPath(c.ready(r))
	if e != nil || hash(raw) != r.NewHash {
		return errors.New("The saved repair changed or is missing. The source stays untouched")
	}
	d, e := decodedLive(codec, raw)
	if e != nil || hash(d) != r.DecodedSHA256 {
		return errors.New("The decoded result differs from the verified repair")
	}
	return nil
}
func startCopyCheck(c copyResult, r copyRecord, row int) {
	ui.easy.working = true
	begin("Verifying the repaired copy.")
	go func() {
		e := verifySavedRepair(c, r)
		emit(event{kind: "workflow", workflow: &workflowResult{action: checkCopyAction, row: row, err: e}})
	}()
}
