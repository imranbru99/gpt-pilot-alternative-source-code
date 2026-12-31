//go:build !unix

package companion

import "os/exec"

func group(*exec.Cmd) {}

func (f *Folder) lock() (func(), error) { return func() {}, nil }
