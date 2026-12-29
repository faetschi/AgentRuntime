// Package cli is the admin commands, as listed in docs/contracts.md.
package cli

import (
	"bufio"
	"cmp"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"text/tabwriter"

	"golang.org/x/term"

	"github.com/faetschi/agentruntime/internal/keys"
	"github.com/faetschi/agentruntime/internal/managerapi"
	"github.com/faetschi/agentruntime/internal/store"
)

const usage = `usage:
  agentruntime user add <name> [--display <text>] | passwd <name> | disable <name> [--no-restart] | enable <name> | list
  agentruntime instance create <id> [--name <text>] [--reuse] | list | stop <id> | delete <id> | keep-running <id> on|off
  agentruntime instance backup <id> | restore <id> <file>
  agentruntime member add <instance> <user> [--admin] | remove <instance> <user> [--no-restart] | list <instance>
in the egress container:
  agentruntime key add <name> [--provider opencode|opencode-go|anthropic] | remove <name> | list
  agentruntime key add <name> --gateway --use anthropic|openai|google|<gateway provider>/<model> [--use …]
  agentruntime key assign <instance> <name>|default|none`

var (
	stdin  io.Reader = os.Stdin
	stdout io.Writer = os.Stdout
)

func Usage() error { return errors.New(usage) }

func Run(ctx context.Context, args []string) error {
	if len(args) < 2 {
		return Usage()
	}
	if args[0] == "key" {
		return key(args[1], args[2:])
	}
	cmd, args := args[0]+" "+args[1], args[2:]

	var display, name string
	var admin, reuse, noRestart bool
	flags := flag.NewFlagSet(cmd, flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	want := 1
	switch cmd {
	case "user add":
		flags.StringVar(&display, "display", "", "")
	case "instance create":
		flags.StringVar(&name, "name", "", "")
		flags.BoolVar(&reuse, "reuse", false, "")
	case "member add":
		flags.BoolVar(&admin, "admin", false, "")
		want = 2
	case "member remove":
		flags.BoolVar(&noRestart, "no-restart", false, "")
		want = 2
	case "user disable":
		flags.BoolVar(&noRestart, "no-restart", false, "")
	case "instance keep-running", "instance restore":
		want = 2
	case "user list", "instance list":
		want = 0
	case "user passwd", "user enable", "instance stop", "instance delete", "instance backup", "member list":
	default:
		return Usage()
	}
	if len(args) < want {
		return Usage()
	}
	pos := args[:want]
	for _, p := range pos {
		if strings.HasPrefix(p, "-") {
			return Usage()
		}
	}
	if err := flags.Parse(args[want:]); err != nil || flags.NArg() != 0 {
		return Usage()
	}

	db, err := store.Open(cmp.Or(os.Getenv("AGENTRUNTIME_DB"), "/data/agentruntime.db"))
	if err != nil {
		return err
	}
	defer db.Close()

	table := tabwriter.NewWriter(stdout, 0, 0, 2, ' ', 0)
	defer table.Flush()

	switch cmd {
	case "user add":
		password, err := readSecret("Password: ", "Again: ")
		if err != nil {
			return err
		}
		return db.AddUser(pos[0], display, password)
	case "user passwd":
		password, err := readSecret("Password: ", "Again: ")
		if err != nil {
			return err
		}
		return db.SetPassword(pos[0], password)
	case "user disable":
		shared, err := db.InstancesOfUser(pos[0])
		if err != nil {
			return err
		}
		if err := db.SetDisabled(pos[0], true); err != nil || noRestart {
			return err
		}
		return restart(ctx, db, table, shared)
	case "user enable":
		return db.SetDisabled(pos[0], false)
	case "user list":
		users, err := db.Users()
		if err != nil {
			return err
		}
		fmt.Fprintln(table, "NAME\tDISPLAY\tLOGIN\tSTATE\tID")
		for _, u := range users {
			login, state := "local", "enabled"
			if u.Company {
				login = "company"
			}
			if u.Disabled {
				state = "disabled"
			}
			fmt.Fprintf(table, "%s\t%s\t%s\t%s\t%s\n", u.Name, u.Display, login, state, u.ID)
		}
	case "member add":
		return db.AddMember(pos[0], pos[1], admin)
	case "member remove":
		if err := db.RemoveMember(pos[0], pos[1]); err != nil || noRestart {
			return err
		}
		return restart(ctx, db, table, []store.Instance{{ID: pos[0]}})
	case "member list":
		if err := db.HasInstance(pos[0]); err != nil {
			return err
		}
		members, err := db.Members(pos[0])
		if err != nil {
			return err
		}
		fmt.Fprintln(table, "NAME\tDISPLAY\tROLE\tSTATE")
		for _, m := range members {
			role, state := "member", "enabled"
			if m.Admin {
				role = "admin"
			}
			if m.Disabled {
				state = "disabled"
			}
			fmt.Fprintf(table, "%s\t%s\t%s\t%s\n", m.Name, m.Display, role, state)
		}
	case "instance create":
		return db.CreateInstance(pos[0], name, reuse)
	case "instance keep-running":
		if pos[1] != "on" && pos[1] != "off" {
			return Usage()
		}
		return db.SetKeepRunning(pos[0], pos[1] == "on")
	default:
		return instanceCommand(ctx, db, table, cmd, pos)
	}
	return nil
}

// instanceCommand is the instance commands that need the manager.
func instanceCommand(ctx context.Context, db *store.Store, out io.Writer, cmd string, pos []string) error {
	if cmd != "instance list" {
		if err := db.HasInstance(pos[0]); err != nil {
			// An earlier delete may have failed after the database part.
			if deleted, _ := db.WasDeleted(pos[0]); cmd != "instance delete" || !deleted {
				return err
			}
		}
	}
	manager, err := managerClient()
	if err != nil {
		return err
	}
	switch cmd {
	case "instance list":
		instances, err := db.Instances()
		if err != nil {
			return err
		}
		fmt.Fprintln(out, "ID\tNAME\tSTATE\tKEEP-RUNNING")
		var failed error
		for _, i := range instances {
			status, err := manager.Status(ctx, i.ID)
			if err != nil {
				status.State, failed = "unknown", err
			}
			fmt.Fprintf(out, "%s\t%s\t%s\t%t\n", i.ID, i.Name, status.State, i.KeepRunning)
		}
		return failed
	case "instance stop":
		if _, err := manager.Stop(ctx, pos[0]); err != nil {
			return err
		}
		return db.Audit("admin", "instance stop", pos[0])
	case "instance delete":
		// The database first, or someone opening it meanwhile would start it again.
		if db.HasInstance(pos[0]) == nil {
			if err := db.DeleteInstance(pos[0]); err != nil {
				return err
			}
		}
		if err := manager.Remove(ctx, pos[0]); err != nil {
			return fmt.Errorf("its container is still there, run the command again: %w", err)
		}
		fmt.Fprintf(out, "Deleted %s. Its data was kept in the volume %s; delete it for good with: docker volume rm %[2]s\n",
			pos[0], managerapi.VolumeName(pos[0]))
	case "instance backup":
		backup, err := manager.Backup(ctx, pos[0])
		if err != nil {
			return err
		}
		fmt.Fprintln(out, backup.File)
		return db.Audit("admin", "instance backup", pos[0])
	case "instance restore":
		if err := manager.Restore(ctx, pos[0], pos[1]); err != nil {
			return err
		}
		return db.Audit("admin", "instance restore "+pos[1], pos[0])
	}
	return nil
}

func managerClient() (*managerapi.Client, error) {
	secret, err := keys.FromEnv()
	if err != nil {
		return nil, err
	}
	return &managerapi.Client{
		BaseURL: cmp.Or(os.Getenv("AGENTRUNTIME_MANAGER_URL"), "http://manager:8081"),
		Token:   secret.Manager(),
	}, nil
}

// restart ends every program in the running ones of these instances: someone who just lost access may have left some.
func restart(ctx context.Context, db *store.Store, out io.Writer, instances []store.Instance) error {
	manager, err := managerClient()
	if err != nil {
		return err
	}
	var failed error
	for _, i := range instances {
		err := func() error {
			status, err := manager.Status(ctx, i.ID)
			if err != nil || status.State != managerapi.Running {
				return err
			}
			if _, err := manager.Stop(ctx, i.ID); err != nil {
				return err
			}
			if err := db.Audit("admin", "instance restart", i.ID); err != nil {
				return err
			}
			// With nobody left it stays stopped.
			if members, _, err := db.Allowed(i.ID); err != nil || len(members) == 0 {
				return err
			}
			if _, err := manager.Ensure(ctx, i.ID); err != nil {
				return err
			}
			fmt.Fprintf(out, "Restarted %s, so nothing they left running goes on.\n", i.ID)
			return nil
		}()
		if err != nil {
			failed = errors.Join(failed, fmt.Errorf("access has ended, but %s was not restarted, so programs they left there may still run. Run this to end them: instance stop %[1]s. Cause: %[2]w", i.ID, err))
		}
	}
	return failed
}

// readSecret asks each prompt on a terminal and wants the same answer, and otherwise takes the first line of standard input.
func readSecret(prompts ...string) (string, error) {
	if f, ok := stdin.(*os.File); ok && term.IsTerminal(int(f.Fd())) {
		typed := make([]string, len(prompts))
		for i, prompt := range prompts {
			fmt.Fprint(os.Stderr, prompt)
			b, err := term.ReadPassword(int(f.Fd()))
			fmt.Fprintln(os.Stderr)
			if err != nil {
				return "", err
			}
			typed[i] = string(b)
		}
		if typed[0] != typed[len(typed)-1] {
			return "", errors.New("the two entries differ")
		}
		return typed[0], nil
	}
	line, err := bufio.NewReader(stdin).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return "", err
	}
	return strings.TrimRight(line, "\r\n"), nil
}
