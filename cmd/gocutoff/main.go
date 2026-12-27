// Command gocutoff reports which third-party Go APIs changed after a coding
// model's training cutoff and writes short notes for coding agents.
package main

import (
	"context"
	"os"
	"os/signal"

	"github.com/phamviet86/public-gocutoff/internal/cli"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	code := cli.Run(ctx, os.Args[1:], os.Stdout, os.Stderr)
	stop()
	os.Exit(code)
}
