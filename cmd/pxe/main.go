package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/eznix86/pxe/internal/app"
	"github.com/eznix86/pxe/internal/cli"
	"github.com/eznix86/pxe/internal/printable"
)

var version = "dev"

func main() {
	if err := run(); err != nil {
		_, _ = fmt.Fprintln(printable.Writer(os.Stderr), "pxe:", err)
		os.Exit(1)
	}
}

func run() error {
	a, err := app.New()
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return cli.Root(a, version).ExecuteContext(ctx)
}
