// Package cli is the admin commands, as listed in docs/reference.md and docs/contracts.md.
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

	"github.com/faetschi/agentruntime/internal/actions"
	"github.com/faetschi/agentruntime/internal/keys"
	"github.com/faetschi/agentruntime/internal/managerapi"
	"github.com/faetschi/agentruntime/internal/store"
)

const usage = `usage:
  agentruntime user add <name> [--display <text>] | passwd <name> | disable <name> [--no-restart] | enable <name> | rename <name> <display> | delete <name> [--no-restart] | admin <name> on|off | list
  agentruntime instance create <id> [--name <text>] [--reuse] | rename <id> <name> | list | stop <id> | delete <id> | keep-running <id> on|off | limited-users <id> on|off
  agentruntime instance backup <id> | restore <id> <file>
  agentruntime member add <instance> <user> [--admin] | remove <instance> <user> [--no-restart] | list <instance>
in the egress container:
  agentruntime key add <name> [--provider opencode|opencode-go|anthropic] | remove <name> | list
  agentruntime key add <name> --gateway --use anthropic|openai|google|<gateway provider>/<model> [--use …]
  agentruntime key assign <instance> <name>|default|none
in the manager container:
  agentruntime volume rm <volume>`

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
	case "user disable", "user delete":
		flags.BoolVar(&noRestart, "no-restart", false, "")
	case "instance keep-running", "instance limited-users", "instance restore", "instance rename", "user admin", "user rename":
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
		theirs, err := actions.Disable(db, pos[0])
		if err != nil || noRestart {
			return err
		}
		return restart(ctx, db, table, theirs)
	case "user enable":
		return db.SetDisabled(pos[0], false)
	case "user rename":
		return db.RenameUser(pos[0], pos[1])
	case "user delete":
		return deleteUser(ctx, db, table, pos[0], !noRestart)
	case "user admin":
		if pos[1] != "on" && pos[1] != "off" {
			return Usage()
		}
		return db.SetPlatformAdmin(pos[0], pos[1] == "on")
	case "user list":
		users, err := db.Users()
		if err != nil {
			return err
		}
		fmt.Fprintln(table, "NAME\tDISPLAY\tLOGIN\tSTATE\tADMIN\tID")
		for _, u := range users {
			login, state := "local", "enabled"
			if u.Company {
				login = "company"
			}
			if u.Disabled {
				state = "disabled"
			}
			admin := "-"
			if u.Admin {
				admin = "admin"
			}
			fmt.Fprintf(table, "%s\t%s\t%s\t%s\t%s\t%s\n", u.Name, u.Display, login, state, admin, u.ID)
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
		err := db.CreateInstance(pos[0], name, reuse)
		if errors.Is(err, store.ErrUsedID) {
			err = fmt.Errorf("%w. Choose another ID, or add --reuse", err)
		}
		return err
	case "instance rename":
		return db.RenameInstance(pos[0], pos[1])
	case "instance keep-running":
		if pos[1] != "on" && pos[1] != "off" {
			return Usage()
		}
		return db.SetKeepRunning(pos[0], pos[1] == "on")
	case "instance limited-users":
		if pos[1] != "on" && pos[1] != "off" {
			return Usage()
		}
		return db.SetLimitedUsers(pos[0], pos[1] == "on")
	default:
		return instanceCommand(ctx, db, table, cmd, pos)
	}
	return nil
}

// instanceCommand is the instance commands that need the manager.
func instanceCommand(ctx context.Context, db *store.Store, out io.Writer, cmd string, pos []string) error {
	if cmd != "instance list" && cmd != "instance delete" {
		if err := db.HasInstance(pos[0]); err != nil {
			return err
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
		fmt.Fprintln(out, "ID\tNAME\tSTATE\tKEEP-RUNNING\tLIMITED-USERS")
		all, failed := manager.List(ctx)
		for _, i := range instances {
			state := cmp.Or(all[i.ID].State, managerapi.Stopped)
			if failed != nil {
				state = "unknown"
			}
			fmt.Fprintf(out, "%s\t%s\t%s\t%t\t%t\n", i.ID, i.Name, state, i.KeepRunning, i.LimitedUsers)
		}
		return failed
	case "instance stop":
		return actions.Stop(ctx, db, manager, pos[0])
	case "instance delete":
		if err := actions.Forget(db, pos[0]); err != nil {
			return err
		}
		if err := manager.Remove(ctx, pos[0]); err != nil {
			return fmt.Errorf("its container is still there, run the command again: %w", err)
		}
		fmt.Fprintf(out, "Deleted %s. Its data was kept in a volume. This shows its name: docker volume ls -q -f label=agentruntime.instance=%[1]s -f name=%s\n"+
			"Delete it for good with: docker exec %s agentruntime volume rm <name>\n",
			pos[0], managerapi.VolumeName(pos[0]), managerapi.ManagerContainer)
		// Said, not done: the key file is in egress, out of edge's reach.
		fmt.Fprintf(out, "If it had an AI key of its own, release it: docker exec -it %s agentruntime key assign %s default\n",
			managerapi.EgressContainer, pos[0])
	case "instance backup":
		file, err := actions.Backup(ctx, db, manager, pos[0])
		if file != "" {
			fmt.Fprintln(out, file)
		}
		// For the admin page, which names a failed one until a later one works.
		state, message := store.JobDone, "Saved as "+file
		if err != nil {
			state, message = store.JobFailed, "Cause: "+err.Error()
		}
		job, jobErr := db.AddJob(pos[0], "backup", "command line")
		if jobErr == nil {
			jobErr = db.SetJob(job.ID, state, message)
		}
		return errors.Join(err, jobErr)
	case "instance restore":
		return actions.Restore(ctx, db, manager, pos[0], pos[1])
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

// deleteUser runs the restarts recorded with the deletion. Interrupted, it marks what is left failed. Killed, the jobs
// stay waiting and edge runs them at its next start.
func deleteUser(ctx context.Context, db *store.Store, out io.Writer, name string, restarting bool) error {
	jobs, err := db.DeleteUser(name, restarting)
	if err != nil {
		return err
	}
	var failed error
	for n, j := range jobs {
		err := restart(ctx, db, out, []store.Instance{{ID: j.Instance}})
		if err != nil && ctx.Err() != nil {
			var left []string
			for _, j := range jobs[n:] {
				left = append(left, j.Instance)
				failed = errors.Join(failed, db.SetJob(j.ID, store.JobFailed, "Cut off. Use Stop to end programs left there."))
			}
			return errors.Join(failed, fmt.Errorf("access has ended, but the restarts were cut off, so programs left in %s may still run. Run instance stop <id> for each. Cause: %w", strings.Join(left, ", "), err))
		}
		state, message := store.JobDone, ""
		if err != nil {
			state, message = store.JobFailed, err.Error()
		}
		failed = errors.Join(failed, err, db.SetJob(j.ID, state, message))
	}
	return failed
}

// restart ends every program in the running ones of these instances: someone who just lost access may have left some.
func restart(ctx context.Context, db *store.Store, out io.Writer, instances []store.Instance) error {
	manager, err := managerClient()
	if err != nil {
		return err
	}
	var failed error
	for _, i := range instances {
		did, err := actions.Restart(ctx, db, manager, i.ID)
		if did == actions.Restarted {
			fmt.Fprintf(out, "Restarted %s, so nothing they left running goes on.\n", i.ID)
		}
		if err != nil && did == actions.LeftStopped {
			failed = errors.Join(failed, fmt.Errorf("access has ended and %s was stopped, but starting it again failed. Cause: %w", i.ID, err))
		} else if err != nil {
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
