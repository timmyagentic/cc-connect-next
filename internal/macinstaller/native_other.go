//go:build !darwin

package macinstaller

import (
	"context"
	"errors"
	"os"
)

func HostArchitecture() (string, error)                           { return "", errors.New("macOS only") }
func VerifyRuntime(context.Context, string, string, string) error { return errors.New("macOS only") }
func ProbeExisting(string) ([]string, error)                      { return nil, errors.New("macOS only") }

func publishDirectory(from, to string) error { return os.Rename(from, to) }
