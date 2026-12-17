//go:build windows

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
)

// No account, profile scan, external executable, or real recovery target.
// The same in-memory probes run in setup, portable and installed builds.
func verifyRuntime() error {
	if queryRegion.Find() != nil || moveNative.Find() != nil {
		return errors.New("Windows memory services are unavailable")
	}
	if fullTOML([]byte("name = \"sample\"\n")).State != "valid" || fullTOML([]byte("broken = [")).State != "invalid" {
		return errors.New("The built-in TOML check failed")
	}
	row := []byte("{\"type\":\"self_test\",\"value\":null}\n")
	if !json.Valid(row) {
		return errors.New("The built-in JSON check failed")
	}
	if _, e := encodeCheckedLog("rollout-self-test.jsonl.zst", row); e != nil {
		return errors.New("The built-in Zstandard check failed")
	}
	if ok, e := checkPrivateDatabase(context.Background(), ":memory:"); e != nil || !ok {
		return errors.New("Windows SQLite could not validate an in-memory database. Check Windows components or use another supported Windows PC")
	}
	sealed, e := protectHistory(row, true)
	if e != nil {
		return errors.New("Windows could not protect the test receipt for this account")
	}
	clear, e := protectHistory(sealed, false)
	if e != nil || !bytes.Equal(row, clear) {
		return errors.New("Windows could not verify the protected test receipt")
	}
	return nil
}
