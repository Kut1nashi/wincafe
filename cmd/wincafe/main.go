package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/Kut1nashi/wincafe/internal/cli"
	"github.com/Kut1nashi/wincafe/internal/power"
)

var version = "0.1.0"

func main() {
	os.Exit(execute(os.Args[1:]))
}

func execute(args []string) int {
	parsed, err := cli.ParseArgs(args, time.Now(), os.Stderr)
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Print(cli.Usage())
			return cli.ExitOK
		}
		fmt.Fprintf(os.Stderr, "wincafe: %v\n", err)
		return cli.ExitUsageError
	}

	switch parsed.Cmd {
	case cli.CmdHelp:
		fmt.Print(cli.Usage())
		return cli.ExitOK
	case cli.CmdVersion:
		fmt.Printf("wincafe %s\n", version)
		return cli.ExitOK
	case cli.CmdStatus:
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		return cli.RunStatus(ctx, parsed.Status, power.NewBackend(), os.Stdout, os.Stderr)
	case cli.CmdRun:
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		return cli.Run(ctx, parsed.Run, cli.RunConfig{
			Backend: power.NewBackend(),
			Stdout:  os.Stdout,
			Stderr:  os.Stderr,
			Stdin:   os.Stdin,
		})
	default:
		return cli.ExitUsageError
	}
}
