package cli

import (
	"cmp"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"text/tabwriter"

	"github.com/faetschi/agentruntime/internal/aikeys"
)

// key runs the AI key commands. They belong in the egress container, so the keys are nowhere else.
func key(cmd string, args []string) error {
	s := aikeys.Store{Dir: cmp.Or(os.Getenv("AGENTRUNTIME_KEYS"), aikeys.Dir)}
	if _, err := os.Stat(s.Dir); err != nil {
		return errors.New("no key folder here: run this in the egress container (docker exec -it agentruntime-egress agentruntime key ...)")
	}
	switch {
	case cmd == "add" && len(args) >= 1:
		k := aikeys.Key{}
		flags := flag.NewFlagSet("key add", flag.ContinueOnError)
		flags.SetOutput(io.Discard)
		flags.StringVar(&k.Provider, "provider", aikeys.OpenCode, "")
		gateway := flags.Bool("gateway", false, "")
		flags.Func("use", "", func(v string) error { k.Use = append(k.Use, v); return nil })
		if err := flags.Parse(args[1:]); err != nil || flags.NArg() != 0 {
			return Usage()
		}
		prompt := "API key: "
		if *gateway {
			k.Provider, prompt = aikeys.Gateway, "Virtual key of the gateway: "
		}
		secret, err := readSecret(prompt)
		if err != nil {
			return err
		}
		k.Secret = strings.TrimSpace(secret)
		return s.Set(args[0], k)
	case cmd == "remove" && len(args) == 1:
		return s.Remove(args[0])
	case cmd == "assign" && len(args) == 2:
		_, before, had, err := s.For(args[0])
		if err != nil {
			return err
		}
		if err := s.Assign(args[0], args[1]); err != nil {
			return err
		}
		_, after, has, err := s.For(args[0])
		if err != nil {
			return err
		}
		fmt.Fprintf(stdout, "Instance %s now uses: %s\n", args[0], args[1])
		// The default key's presence is not known here, so moving from or to it counts as a change.
		if had != has || before.Provider != after.Provider || !slices.Equal(before.Use, after.Use) || args[1] == aikeys.Default {
			fmt.Fprintln(stdout, "If it is running, stop it and open it again, so it shows the right models.")
		}
		return nil
	case cmd == "list" && len(args) == 0:
		list, err := s.List()
		if err != nil {
			return err
		}
		table := tabwriter.NewWriter(stdout, 0, 0, 2, ' ', 0)
		fmt.Fprintln(table, "KEY\tPROVIDER\tINSTANCES")
		for _, e := range list {
			provider := cmp.Or(e.Provider, "-")
			if len(e.Use) > 0 {
				provider += " (" + strings.Join(e.Use, ", ") + ")"
			}
			fmt.Fprintf(table, "%s\t%s\t%s\n", e.Name, provider, cmp.Or(strings.Join(e.Instances, ", "), "-"))
		}
		fmt.Fprintf(table, "%s\t\tall others (OPENCODE_API_KEY, if set)\n", aikeys.Default)
		return table.Flush()
	}
	return Usage()
}
