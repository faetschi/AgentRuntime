package edge

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/faetschi/agentruntime/internal/aikeys"
	"github.com/faetschi/agentruntime/internal/managerapi"
	"github.com/faetschi/agentruntime/internal/store"
)

// What the admin overview shows: what needs the admin, what runs, and the audit log in sentences.

// failedFor is how long the overview names an instance whose last action failed.
const failedFor = 7 * 24 * time.Hour

// piece is a part of a sentence, a link if it has an address.
type piece struct{ Text, Href string }

// notice is something the admin should know. Level is "bad" when something does not work, "warn" when it soon may
// not, and "hint" when something waits for them.
type notice struct {
	Level, Title, Text string
	Run                string // a command on the server that says more
	Links              []piece
}

func count(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return strconv.Itoa(n) + " " + many
}

// some shortens a long list of links; the rest is one link to where they all are.
func some(links []piece, all string) []piece {
	const most = 6
	if len(links) <= most {
		return links
	}
	return append(slices.Clone(links[:most]), piece{fmt.Sprintf("%d more", len(links)-most), all})
}

func instanceHref(id string) string { return "/admin/instances/" + url.PathEscape(id) }
func personHref(name string) string { return "/admin/people/" + url.PathEscape(name) }

// place is an instance that runs, or that something is being done with.
type place struct {
	store.Instance
	Job string // what is being done with it
}

func (a *admin) overview() {
	users, err1 := a.store.Users()
	instances, err2 := a.store.Instances()
	memberships, err3 := a.store.Memberships()
	latest, err4 := a.store.AuditEntries("", "", 0, 12)
	unfinished, err5 := a.store.UnfinishedJobs()
	if err := errors.Join(err1, err2, err3, err4, err5); err != nil {
		fail(a.w, err)
		return
	}
	// All at once: each may take its whole time when something is down, which is when this page is looked at.
	var states map[string]string
	var limits managerapi.Limits
	var listing aikeys.Listing
	var limitErr, keyErr error
	var wg sync.WaitGroup
	wg.Go(func() { states = a.states(a.r.Context(), instances) })
	wg.Go(func() { listing, keyErr = a.listKeys() })
	wg.Go(func() {
		ctx, cancel := context.WithTimeout(a.r.Context(), 5*time.Second)
		defer cancel()
		if limits, limitErr = a.manager.Limits(ctx); limitErr != nil {
			slog.Warn("reading the manager's limits", "error", limitErr)
		}
	})
	wg.Wait()

	names := instanceNames(instances)
	link := func(id string) piece { return piece{cmp.Or(names[id], id), instanceHref(id)} }
	doing := jobTexts(unfinished)
	var running, busy []place
	unknown := 0
	for _, i := range byName(instances) {
		if states[i.ID] == unknownState {
			unknown++
		}
		switch p := (place{i, doing[i.ID]}); {
		case states[i.ID] == managerapi.Running:
			running = append(running, p)
		case p.Job != "":
			busy = append(busy, p)
		}
	}

	var notices []notice
	add := func(level, title, text string, links ...piece) {
		notices = append(notices, notice{Level: level, Title: title, Text: text, Links: some(links, "/admin/instances")})
	}
	if limitErr != nil || unknown > 0 {
		add("bad", "The part that runs the instances does not answer", "Instances can't be opened, stopped or backed up until it does. To see why, run this on the server:")
		notices[len(notices)-1].Run = "docker logs " + managerapi.ManagerContainer
	}
	disk := data(nil)
	if limits.DiskTotal > 0 {
		disk = data{"Free": limits.DiskFree >> 30, "Total": limits.DiskTotal >> 30,
			"Bar": size{Percent: int(100 - limits.DiskFree*100/limits.DiskTotal), Over: diskLow(limits)}}
	}
	// Before the manager refuses starts, at half of this.
	if diskLow(limits) {
		text := "Below " + gb(min(limits.DiskTotal/20, 5<<30)) + " no instance starts and backups are refused. "
		if limits.Low(20, 5<<30) {
			text = "No instance starts now, and backups are refused. "
		}
		if limits.FilesTotal > 0 {
			text += fmt.Sprintf("There is room for %.1f million more files, of %.1f million. ", float64(limits.FilesFree)/1e6, float64(limits.FilesTotal)/1e6)
		}
		add("bad", fmt.Sprintf("The disk is nearly full: %d of %d GB are free.", limits.DiskFree>>30, limits.DiskTotal>>30),
			text+"On the server, delete old backups and the data of deleted instances. The setup guide says how, under Disk.")
		if ids := a.unmeasured(); len(ids) > 0 {
			add("warn", count(len(ids), "running instance", "running instances")+" could not be measured",
				"It is not known whether that is more than the disk limit allows.", links(ids, link)...)
		}
	}
	var failed []piece
	for _, i := range instances {
		jobs, err := a.store.Jobs(i.ID)
		if err != nil {
			fail(a.w, err)
			return
		}
		if len(jobs) > 0 && jobs[0].State == store.JobFailed && since(jobs[0].At) < failedFor {
			p := link(i.ID)
			failed = append(failed, piece{p.Text + ": " + jobs[0].Action + ", " + ago(jobs[0].At), p.Href})
		}
	}
	if len(failed) > 0 {
		add("bad", "The last action failed on "+count(len(failed), "instance", "instances"), "The instance's page says why, and lets you try again.", failed...)
	}
	switch withDefault := len(instances) - assigned(listing, names); {
	case keyErr != nil:
		add("bad", "The AI keys can't be read right now", "The AI may not work in any instance. To see why, run this on the server:")
		notices[len(notices)-1].Run = "docker logs " + managerapi.EgressContainer
	case listing.DefaultProvider == "" && withDefault > 0:
		add("warn", "No default AI key is set, and "+count(withDefault, "instance uses it", "instances use it"),
			"There is no AI in them until you give them another key, or set a default one on the server.", piece{"AI keys", "/admin/keys"})
	}
	sizes, at := a.sizes(nil) // what there is: looking at this page measures nothing
	var over []piece
	for _, i := range instances {
		if v, is := sizes[i.ID].Over(); is {
			p := link(i.ID)
			over = append(over, piece{p.Text + ": " + overLimit(v).holds(), p.Href})
		}
	}
	if len(over) > 0 {
		add("warn", count(len(over), "instance holds", "instances hold")+" more than the disk limit",
			"Measured "+ago(at.UTC().Format(time.RFC3339))+". While the server's disk is low, such an instance is stopped and does not start. Its members can delete files they don't need.", over...)
	}
	if limitErr == nil && len(running) >= limits.MaxRunning {
		add("warn", fmt.Sprintf("All %d places for running instances are taken", limits.MaxRunning),
			"Opening another one stops the one unused for longest. If all are in use, people have to wait.")
	}
	var waiting []piece
	for _, u := range users {
		if !u.Disabled && !u.Admin && !slices.ContainsFunc(memberships, func(m store.Membership) bool { return m.User == u.Name }) {
			waiting = append(waiting, piece{u.Display, personHref(u.Name)})
		}
	}
	if len(waiting) > 0 {
		notices = append(notices, notice{Level: "hint", Title: count(len(waiting), "person is", "people are") + " in no instance yet",
			Text: "They can log in, but see nothing until you add them to one.", Links: some(waiting, "/admin/people")})
	}
	order := []string{"bad", "warn", "hint"}
	slices.SortStableFunc(notices, func(a, b notice) int { return slices.Index(order, a.Level) - slices.Index(order, b.Level) })
	problems := len(slices.DeleteFunc(slices.Clone(notices), func(n notice) bool { return n.Level == "hint" }))

	disabled := 0
	for _, u := range users {
		if u.Disabled {
			disabled++
		}
	}
	limit := "unknown"
	if limitErr == nil {
		limit = strconv.Itoa(limits.MaxRunning)
	}
	a.page(http.StatusOK, "overview", data{"People": len(users), "Disabled": disabled, "Instances": len(instances), "Unknown": unknown,
		"Running": running, "Free": max(limits.MaxRunning-len(running), 0), "Limit": limit, "Busy": busy,
		"Notices": notices, "Problems": problems, "Disk": disk, "Log": tell(latest, users, instances), "Idle": a.idleText()})
}

func links(ids []string, link func(string) piece) (all []piece) {
	for _, id := range ids {
		all = append(all, link(id))
	}
	return all
}

// assigned counts the instances that do not use the default key.
func assigned(l aikeys.Listing, known map[string]string) (n int) {
	for _, k := range l.Keys {
		for _, id := range k.Instances {
			if known[id] != "" {
				n++
			}
		}
	}
	return n
}

func instanceNames(all []store.Instance) map[string]string {
	names := map[string]string{}
	for _, i := range all {
		names[i.ID] = i.Name
	}
	return names
}

func displayNames(all []store.User) map[string]string {
	names := map[string]string{}
	for _, u := range all {
		names[u.Name] = u.Display
	}
	return names
}

// byName sorts as people look for them, whatever the case.
func byName(all []store.Instance) []store.Instance {
	return slices.SortedStableFunc(slices.Values(all), func(a, b store.Instance) int {
		return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
	})
}

// jobTexts says what is being done with an instance, by ID.
func jobTexts(unfinished []store.Job) map[string]string {
	texts := map[string]string{}
	for _, j := range unfinished {
		if texts[j.Instance] == "" { // the oldest runs, the others wait
			texts[j.Instance] = cmp.Or(map[string]string{"backup": "Backing up", "stop": "Stopping", "restart": "Restarting", "delete": "Deleting"}[j.Action], j.Action) + " now"
		}
	}
	return texts
}

func (e *edge) idleText() string {
	if e.idle >= time.Minute && e.idle%time.Minute == 0 {
		return count(int(e.idle.Minutes()), "minute", "minutes")
	}
	return e.idle.String()
}

func since(at string) time.Duration {
	t, err := time.Parse(time.RFC3339, at)
	if err != nil {
		return 0
	}
	return time.Since(t)
}

// ago is a stored time for people, who are in any time zone.
func ago(at string) string {
	switch d := since(at); {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%d min ago", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%d h ago", int(d.Hours()))
	case d < 7*24*time.Hour:
		return count(int(d.Hours()/24), "day", "days") + " ago"
	}
	return "on " + at[:min(len(at), len(time.DateOnly))]
}

// line is an audit entry in words. The entry itself is what was recorded.
type line struct {
	store.Entry
	Ago  string
	Who  piece
	What []piece
}

// sentences has the audit log's actions in words. {i} is the instance and {u} the person it was about.
var sentences = map[string]string{
	"login":                                 "logged in",
	"logout":                                "logged out",
	"company login":                         "logged in with the company account",
	"company login failed":                  "tried to log in, but is disabled",
	"first company login":                   "logged in for the first time, with the company account",
	"sessions ended by provider":            "logged {u} out, as the company account no longer allows it",
	"enter":                                 "opened {i}",
	"start":                                 "started {i}",
	"stop idle":                             "stopped {i}, as nobody used it",
	"stop to make room":                     "stopped {i} to make room for another",
	"stop over its disk limit":              "stopped {i}, as it was over its disk limit",
	"stop with files that can't be counted": "stopped {i}, as its files can't be counted",
	"user add":                              "created the user {u}",
	"user passwd":                           "set a new password for {u}",
	"user enable":                           "enabled {u}",
	"user disable":                          "disabled {u}",
	"user admin on":                         "made {u} a platform admin",
	"user admin off":                        "took the platform admin role from {u}",
	"member add admin=true":                 "made {u} an instance admin of {i}",
	"member add admin=false":                "made {u} a member of {i}",
	"member remove":                         "removed {u} from {i}",
	"instance create":                       "created {i}",
	"instance rename":                       "renamed {i}",
	"instance delete":                       "deleted {i}",
	"instance stop":                         "stopped {i}",
	"instance restart":                      "restarted {i}",
	"instance backup":                       "backed up {i}",
	"instance keep-running true":            "turned keep running on for {i}",
	"instance keep-running false":           "turned keep running off for {i}",
	"key assign " + aikeys.Default:          "gave {i} the default AI key",
	"key assign " + aikeys.None:             "took the company's AI key from {i}",
}

// inWords is what was done, for a sentence that starts with who did it.
func inWords(action string) string {
	if s := sentences[action]; s != "" {
		return s
	}
	for _, verb := range []string{"stop", "backup", "restart", "delete"} {
		text := map[string]string{"backup": "back up"}[verb]
		switch action {
		case "instance " + verb + " failed":
			return "could not " + cmp.Or(text, verb) + " {i}"
		case "instance " + verb + " interrupted":
			return "was interrupted by a restart while trying to " + cmp.Or(text, verb) + " {i}"
		}
	}
	if key, ok := strings.CutPrefix(action, "key assign "); ok {
		return "gave {i} the AI key " + key
	}
	if file, ok := strings.CutPrefix(action, "instance restore "); ok {
		return "restored {i} from " + file
	}
	return action
}

var blank = regexp.MustCompile(`\{[iu]\}`)

func tell(entries []store.Entry, users []store.User, instances []store.Instance) []line {
	people, places := displayNames(users), instanceNames(instances)
	lines := make([]line, len(entries))
	for n, e := range entries {
		person := func(name string) piece {
			if display, ok := people[name]; ok {
				return piece{display, personHref(name)}
			}
			return piece{Text: name}
		}
		about := map[string]piece{}
		instance, user := e.Target, e.Target
		if strings.HasPrefix(e.Action, "member ") {
			instance, user, _ = strings.Cut(e.Target, " ")
		}
		about["{u}"], about["{i}"] = person(user), piece{Text: instance}
		if name, ok := places[instance]; ok {
			about["{i}"] = piece{name, instanceHref(instance)}
		}
		var what []piece
		text := inWords(e.Action)
		at := 0
		for _, m := range blank.FindAllStringIndex(text, -1) {
			what = append(what, piece{Text: text[at:m[0]]}, about[text[m[0]:m[1]]])
			at = m[1]
		}
		what = append(what, piece{Text: text[at:]})
		who := person(e.Actor)
		switch e.Actor {
		case "edge":
			who.Text = "AgentRuntime"
		case "command line":
			who.Text = "Someone on the server"
		}
		lines[n] = line{e, ago(e.At), who, what}
		lines[n].At = when(e.At)
	}
	return lines
}
