//go:build !linux

package modules

import "errors"

func deleteModule(string) error { return errors.ErrUnsupported }
