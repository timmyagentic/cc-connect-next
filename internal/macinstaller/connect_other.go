//go:build !darwin

package macinstaller

import (
	"context"
	"errors"
)

type ConnectOptions struct {
	ProjectDir                                                string
	InstallLarkCLI, ConfirmNewScan, ConfirmFullAccess, OpenQR bool
}

func (i Installer) Connect(context.Context, ConnectOptions, func(State)) (State, error) {
	return i.state("connect", "blocked", "macos_only"), errors.New("macOS only")
}
func (i Installer) Permissions(context.Context) (State, error) {
	return i.state("permissions", "blocked", "macos_only"), errors.New("macOS only")
}
