package cli

import (
	"context"
	"errors"
)

func Usage() error { return errors.New("not built yet") }

func Run(ctx context.Context, args []string) error { return Usage() }
