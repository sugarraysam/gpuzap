package modules

import "golang.org/x/sys/unix"

func deleteModule(name string) error { return unix.DeleteModule(name, unix.O_NONBLOCK) }
