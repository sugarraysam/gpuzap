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
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, unix.SIGTERM, unix.SIGHUP)
	go func() {
		<-ctx.Done()
		stop() // a second signal stops gpuzap without cleaning up
	}()
	err := cli.Execute(ctx, cli.New(version))
	stop()
	os.Exit(int(cli.ExitCode(err)))
}
