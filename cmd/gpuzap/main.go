package main

import (
	"context"
	"os"
	"os/signal"

	"golang.org/x/sys/unix"

	"github.com/sugarraysam/gpuzap/internal/cli"
)

var version = "dev"

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, unix.SIGTERM)
	// The first signal lets a run clean up; a second one kills it.
	context.AfterFunc(ctx, stop)
	err := cli.New(version).ExecuteContext(ctx)
	stop()
	if err != nil {
		os.Exit(1)
	}
}
