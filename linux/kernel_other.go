//go:build !linux

package linux

func kernelRelease() string { return "" }
