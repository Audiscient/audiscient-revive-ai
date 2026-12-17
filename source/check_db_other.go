//go:build !windows

package main

import (
	"context"
	"errors"
)

func checkPrivateDatabase(context.Context, string) (bool, error) {
	return false, errors.New("The SQLite check requires Windows")
}
func databaseCheck(context.Context, []byte) (bool, error) {
	return false, errors.New("The SQLite check requires Windows")
}
