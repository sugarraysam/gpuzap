package main

import (
	"context"
	"os"

	"github.com/sugarraysam/gpuzap/internal/cli"
)

var version = "dev"

func main() {
	os.Exit(int(cli.ExitCode(cli.Execute(context.Background(), cli.New(version)))))
}
