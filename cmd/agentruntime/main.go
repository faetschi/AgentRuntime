// Command agentruntime is the whole control plane: the edge, manager and egress services and the admin commands.
package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/faetschi/agentruntime/internal/cli"
	"github.com/faetschi/agentruntime/internal/edge"
	"github.com/faetschi/agentruntime/internal/egress"
	"github.com/faetschi/agentruntime/internal/manager"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "agentruntime:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string) error {
	if len(args) == 0 {
		return cli.Usage()
	}
	switch args[0] {
	case "edge":
		return edge.Run(ctx)
	case "manager":
		return manager.Run(ctx)
	case "egress":
		return egress.Run(ctx)
	case "volume":
		if len(args) != 3 || args[1] != "rm" {
			return cli.Usage()
		}
		return manager.RemoveVolume(ctx, args[2])
	default:
		return cli.Run(ctx, args)
	}
}
