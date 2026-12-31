//go:build !darwin && !linux

package macinstaller

import "errors"

func lock(string) (func(), error) { return nil, errors.New("macOS installer unsupported") }
