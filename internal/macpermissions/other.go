//go:build !darwin || !cgo

package macpermissions

import "errors"

func Offer()                                                   {}
func Run(_ string) error                                       { return errors.New("permissions requires the native macOS build") }
func Serve(_ []string, _ func(string) map[string]string) error { return Run("") }
func Status() (bool, bool, bool)                               { return false, false, false }
