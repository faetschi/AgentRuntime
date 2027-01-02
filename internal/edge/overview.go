package edge

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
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

// failedFor is how long the admin pages name an action that failed.
const failedFor = 7 * 24 * time.Hour

// piece is a part of a sentence, a link if it has an address.
type piece struct {
	Text, Href string
	Tag        string // tells AgentRuntime and the command line from a person who has such a name
}

// notice is something the admin should know. Level is "bad" when something does not work, "warn" when it soon may
// not, "unsure" when it is not known whether it works, and "hint" when something waits for them.
type notice struct {
	Level, Title, Text string
	Run                string // a command on the server that says more
	Guide              string // the address of the guide that says how
	Links, More        []piece
}

const (
	diskGuide    = "https://github.com/faetschi/AgentRuntime/blob/main/docs/disk.md#make-room-on-the-server"
	gatewayGuide = "https://github.com/faetschi/AgentRuntime/blob/main/docs/ai-gateway.md#limit-money-tokens-or-both"
)

func count(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return strconv.Itoa(n) + " " + many
}

// failedJobs are the recent actions that failed. Those in again can be tried again: deleting for an instance that was
// deleted, and everything else for one that is there. Those in reused are deletions of an earlier instance whose ID is
// used again: trying them again would delete the new one.
func (e *edge) failedJobs(names map[string]string) (again, reused []store.Job, err error) {
	jobs, err := e.store.FailedJobs(time.Now().Add(-failedFor))
	for _, j := range jobs {
		switch exists := names[j.Instance] != ""; {
		case exists != (j.Action == "delete"):
			again = append(again, j)
		case exists:
			reused = append(reused, j)
		}
	}
	return again, reused, err
}

// loginOff is why the way this person logs in does not work, or "" if it does.
func (e *edge) loginOff(u store.User) string {
	switch {
	case !u.Company && e.localOff:
		return "password login is turned off"
	case u.Company && e.company.issuer == "":
		return "company login is turned off"
	case u.Company && e.company.issuer != u.Issuer:
		return "their company account is from another provider than the one set now"
	}
	return ""
}

func instanceHref(id string) string { return "/admin/instances/" + url.PathEscape(id) }
func personHref(name string) string { return "/admin/people/" + url.PathEscape(name) }

// place is an instance that runs, or that something is being done with.
type place struct {
	store.Instance
	Job  string // what is being done with it
	Lamp lamp
	Href string // "" for one without a page
	Gone bool   // not in the database, though its container runs
}

func (a *admin) overview() {
	users, err1 := a.store.Users()
	instances, err2 := a.store.Instances()
	memberships, err3 := a.store.Memberships()
	latest, err4 := a.store.AuditEntries("", "", 0, 8)
	unfinished, err5 := a.store.UnfinishedJobs()
	names := instanceNames(instances)
	failures, reused, err6 := a.failedJobs(names)
	if err := errors.Join(err1, err2, err3, err4, err5, err6); err != nil {
		fail(a.w, err)
		return
	}
	// All at once: each may take its whole time when something is down, which is when this page is looked at.
	var states map[string]managerapi.Status
	var limits managerapi.Limits
	var listing aikeys.Listing
	var healths map[string]managerapi.Health
	var stateErr, limitErr, keyErr, healthErr error
	var wg sync.WaitGroup
	wg.Go(func() { states, stateErr = a.listStates(a.r.Context()) })
	wg.Go(func() { listing, keyErr = a.listKeys() })
	wg.Go(func() { healths, healthErr = a.healths(a.r.Context()) })
	wg.Go(func() {
		ctx, cancel := context.WithTimeout(a.r.Context(), 5*time.Second)
		defer cancel()
		if limits, limitErr = a.manager.Limits(ctx); limitErr != nil {
			slog.Warn("reading the manager's limits", "error", limitErr)
		}
	})
	wg.Wait()

	link := func(id string) piece { return piece{Text: cmp.Or(names[id], id), Href: instanceHref(id)} }
	doing := jobTexts(unfinished)
	sizes, at := a.sizes(nil) // what there is: looking at this page measures nothing
	var running, busy []place
	var unasked []piece                      // that run, and nobody knows how they do
	var down []piece                         // though they should run
	var silent, fullMemory, fullDisk []piece // the last two only nearly
	for _, i := range byName(instances) {
		disk := diskText(sizes, at, i.ID)
		h := a.healthNow(i.ID, healthErr == nil, cmp.Or(states[i.ID].State, managerapi.Stopped), doing[i.ID], healths[i.ID], disk)
		p := link(i.ID)
		if healthErr == nil && h.Running && !h.Measured && doing[i.ID] == "" && !h.JustStarted {
			unasked = append(unasked, p)
		}
		if h.Silent {
			silent = append(silent, p)
		}
		if h.Memory != nil && h.Memory.Near() {
			fullMemory = append(fullMemory, piece{Text: p.Text + ": " + h.Memory.Text + " of " + h.Limit, Href: p.Href})
		}
		if !disk.Home.Over && !disk.Tmp.Over && (disk.Home.Near() || disk.Tmp.Near()) {
			most := disk.Home
			if disk.Tmp.Percent > most.Percent {
				most = disk.Tmp
			}
			fullDisk = append(fullDisk, piece{Text: p.Text + ": " + most.Text + " of " + disk.Limit, Href: p.Href})
		}
		switch p := (place{Instance: i, Job: doing[i.ID], Lamp: lamp{h.Kind, h.Word}, Href: instanceHref(i.ID)}); {
		case states[i.ID].State == managerapi.Running:
			running = append(running, p)
		case p.Job != "":
			busy = append(busy, p)
		case i.KeepRunning && stateErr == nil:
			down = append(down, link(i.ID))
		}
	}
	// What runs without an instance takes a place too.
	var gone []piece
	for _, id := range slices.Sorted(maps.Keys(states)) {
		if names[id] != "" || states[id].State != managerapi.Running {
			continue
		}
		p := place{Instance: store.Instance{ID: id, Name: id}, Job: doing[id], Lamp: lamp{"unchecked", justStarted}}
		// The instances were read before the manager was asked: one created in between is no leftover.
		var missing store.NoInstance
		if err := a.store.HasInstance(id); err == nil {
			p.Href = instanceHref(id)
			running = append(running, p)
			continue
		} else if !errors.As(err, &missing) {
			fail(a.w, err)
			return
		}
		p.Gone, p.Lamp = true, lamp{"failed", "Unknown, but running"}
		deleted, err := a.store.WasDeleted(id)
		if err != nil {
			fail(a.w, err)
			return
		}
		if deleted {
			p.Href, p.Lamp.Word = instanceHref(id), "Deleted, still running"
		}
		if p.Job != "" {
			p.Lamp = lamp{"busy", p.Job}
		}
		running = append(running, p)
		if p.Job == "" {
			name := id
			if !deleted { // no page to delete it on, so it is removed on the server, where it has this name
				name = managerapi.ContainerName(id)
			}
			gone = append(gone, piece{Text: name, Href: p.Href})
		}
	}

	slices.SortStableFunc(running, func(a, b place) int {
		return slices.Index(lampOrder, a.Lamp.Kind) - slices.Index(lampOrder, b.Lamp.Kind)
	})

	var notices []notice
	add := func(level, title, text string, links ...piece) {
		most := min(len(links), 6)
		notices = append(notices, notice{Level: level, Title: title, Text: text, Links: links[:most], More: links[most:]})
	}
	if limitErr != nil || stateErr != nil {
		add("bad", "The part that runs the instances does not answer", "Instances can't be opened, stopped or backed up until it does. To see why, run this on the server:")
		notices[len(notices)-1].Run = "docker logs " + managerapi.ManagerContainer
	}
	disk := data(nil)
	if limitErr == nil && limits.DiskTotal == 0 {
		add("warn", "It is not known how full the server's disk is", "So nobody is warned before it is full, and instances over their disk limit are not stopped. Look at it on the server:")
		notices[len(notices)-1].Run = "df -h"
	}
	if limits.DiskTotal > 0 {
		// Used is counted from what is shown as free, so that the two add up.
		disk = data{"Free": room(limits.DiskFree), "Used": room((limits.DiskTotal>>30 - limits.DiskFree>>30) << 30), "Total": room(limits.DiskTotal),
			"Bar": size{Percent: int(100 - limits.DiskFree*100/limits.DiskTotal), Over: diskLow(limits)}}
	}
	// Before the manager refuses starts, at half of this.
	if diskLow(limits) {
		text := "Backups are refused now. Below " + gb(limits.Least(managerapi.StartLevel)) + " no instance starts, and restores are refused too. "
		if limits.Low(managerapi.StartLevel) {
			text = "No instance starts now, and backups and restores are refused. "
		}
		if limits.FilesTotal > 0 {
			text += fmt.Sprintf("There is room for %.1f million more files, of %.1f million. ", float64(limits.FilesFree)/1e6, float64(limits.FilesTotal)/1e6)
		}
		add("bad", fmt.Sprintf("The disk is nearly full: %d of %d GB are free.", limits.DiskFree>>30, limits.DiskTotal>>30),
			text+"On the server, delete old backups and the data of deleted instances.")
		notices[len(notices)-1].Guide = diskGuide
		if ids := a.unmeasured(); len(ids) > 0 {
			add("warn", count(len(ids), "running instance", "running instances")+" could not be measured",
				"It is not known whether that is more than the disk limit allows.", links(ids, link)...)
		}
	}
	var failed []piece
	for _, j := range failures {
		p := link(j.Instance)
		p.Text += ": " + j.Action + ", " + ago(j.At)
		failed = append(failed, p)
	}
	if len(failed) > 0 {
		add("bad", count(len(failed), "action", "actions")+" failed", "The instance's page says why, and lets you try again. This goes away when it works there, or after 7 days.", failed...)
	}
	if len(reused) > 0 {
		var ids []piece
		for _, j := range reused {
			ids = append(ids, link(j.Instance))
		}
		add("bad", count(len(ids), "instance has", "instances have")+" the ID of an earlier one whose deletion failed",
			"What ran in the earlier one may still run in the new one: stop the new one once to end that. Check its AI key too, as it may be that of the earlier one. Don't delete it: that would delete the new one.", ids...)
	}
	if len(gone) > 0 {
		add("bad", count(len(gone), "container runs", "containers run")+" without an instance",
			"The instance was deleted or was never known here, but its container still takes a place for running instances. With a link: delete it again on that page. Without: remove the container on the server.", gone...)
	}
	if len(down) > 0 {
		add("warn", count(len(down), "instance is", "instances are")+" stopped, but set to keep running",
			"AgentRuntime keeps trying to start them. If that goes on, for example because the disk is low or all places are taken, this says why, on the server:", down...)
		notices[len(notices)-1].Run = "docker logs " + managerapi.EdgeContainer
	}
	switch withDefault := len(instances) - assigned(listing, names); {
	case keyErr != nil:
		add("bad", "The AI keys can't be read right now", "The AI may not work in any instance. To see why, run this on the server:")
		notices[len(notices)-1].Run = "docker logs " + managerapi.EgressContainer
	case listing.DefaultProvider == "" && withDefault > 0:
		add("warn", "No default AI key is set, and "+count(withDefault, "instance uses it", "instances use it"),
			"There is no AI in them until you give them another key, or set a default one on the server.", piece{Text: "AI keys", Href: "/admin/keys"})
	}
	if len(silent) > 0 {
		add("bad", count(len(silent), "instance does", "instances do")+" not answer", "It runs, but nobody can use it. Stop it, then open it again. That ends what runs in it; files and chats stay.", silent...)
	}
	if len(fullMemory) > 0 {
		add("warn", "Memory nearly full in "+count(len(fullMemory), "instance", "instances"), "When it runs out, programs in the instance are ended. Its members can end programs they don't need, or you stop the instance.", fullMemory...)
	}
	if len(fullDisk) > 0 {
		add("warn", "Disk nearly full in "+count(len(fullDisk), "instance", "instances"), "Its members can delete files they don't need.", fullDisk...)
	}
	if len(unasked) > 0 {
		add("unsure", "Not known how "+count(len(unasked), "instance does", "instances do"), "It runs, but nobody could ask it. If that goes on for some minutes, stop it and open it again. To see why, run this on the server:", unasked...)
		notices[len(notices)-1].Run = "docker logs " + managerapi.EdgeContainer
	}
	var spent, nearlySpent, uncounted, unlimited []piece
	for _, k := range listing.Keys {
		href := "/admin/keys/" + url.PathEscape(k.Name)
		if k.BudgetError {
			uncounted = append(uncounted, piece{Text: k.Name, Href: href})
		}
		if len(k.NoPrice) > 0 {
			unlimited = append(unlimited, piece{Text: k.Name + ": " + strings.Join(k.NoPrice, ", "), Href: href})
		}
		budgets := budgetsOf(k, a.euros) // the one nearer to its limit decides
		p := piece{Text: k.Name + ": " + inLine(budgets), Href: href}
		if slices.ContainsFunc(budgets, func(b budget) bool { return b.Share.Over }) {
			spent = append(spent, p)
		} else if slices.ContainsFunc(budgets, func(b budget) bool { return b.Share.Near() }) {
			nearlySpent = append(nearlySpent, p)
		}
	}
	change := "Give its instances another key, or change the budget on the AI gateway's own page."
	if a.euros > 0 {
		change += " Euros are converted from US dollars, " + rate(a.euros) + "."
	}
	if len(spent) > 0 {
		add("bad", count(len(spent), "AI key has", "AI keys have")+" used up the budget", refuses(listing.Keys, time.Now())+change, spent...)
		notices[len(notices)-1].Guide = gatewayGuide
	}
	if len(nearlySpent) > 0 {
		add("warn", count(len(nearlySpent), "AI key has", "AI keys have")+" nearly used up the budget", "Once it is used up, the AI gateway refuses requests until the budget starts again. "+change, nearlySpent...)
		notices[len(notices)-1].Guide = gatewayGuide
	}
	if len(unlimited) > 0 {
		add("warn", count(len(unlimited), "AI key has", "AI keys have")+" a budget that may not stop it", "These models were used, but cost nothing so far, so they may have no price in the AI gateway. Then only a token limit stops them, not money.", unlimited...)
		notices[len(notices)-1].Guide = gatewayGuide
	}
	if len(uncounted) > 0 {
		add("unsure", "Not known what "+count(len(uncounted), "AI key has", "AI keys have")+" spent", "The AI gateway did not answer, or does not know the key. If that goes on, look on the gateway's own page whether the key is still there, and replace it here if not.", uncounted...)
	}
	var over []piece
	for _, i := range instances {
		if v, is := sizes[i.ID].Over(); is {
			p := link(i.ID)
			p.Text += ": " + overLimit(v).holds()
			over = append(over, p)
		}
	}
	if len(over) > 0 {
		text := "Its members can delete files they don't need. If the server's disk runs low, such an instance is stopped and does not start."
		if diskLow(limits) {
			text = "While the server's disk is low, such an instance is stopped and does not start. Make room on the server first: then its members can open it and delete files."
		}
		add("warn", count(len(over), "instance holds", "instances hold")+" more than the disk limit",
			"Measured "+ago(at.UTC().Format(time.RFC3339))+". "+text, over...)
	}
	if limitErr == nil && len(running) >= limits.MaxRunning {
		add("warn", fmt.Sprintf("All %d places for running instances are taken", limits.MaxRunning),
			"Opening another one stops the one unused for longest. If all are in use, people have to wait.")
	}
	var waiting []piece
	for _, u := range users {
		if !u.Disabled && !u.Admin && a.loginOff(u) == "" && !slices.ContainsFunc(memberships, func(m store.Membership) bool { return m.User == u.Name }) {
			waiting = append(waiting, piece{Text: u.Display, Href: personHref(u.Name)})
		}
	}
	if len(waiting) > 0 {
		add("hint", count(len(waiting), "person is", "people are")+" in no instance yet", "They can log in, but see nothing until you add them to one.", waiting...)
	}
	order := []string{"bad", "warn", "unsure", "hint"}
	slices.SortStableFunc(notices, func(a, b notice) int { return slices.Index(order, a.Level) - slices.Index(order, b.Level) })
	problems := len(slices.DeleteFunc(slices.Clone(notices), func(n notice) bool { return n.Level == "hint" || n.Level == "unsure" }))
	notAllKnown := healthErr != nil && len(states) > 0 || slices.ContainsFunc(notices, func(n notice) bool { return n.Level == "unsure" })

	disabled := 0
	for _, u := range users {
		if u.Disabled {
			disabled++
		}
	}
	stopped := 0
	for _, i := range instances {
		if states[i.ID].State != managerapi.Running {
			stopped++
		}
	}
	named := 0
	for _, k := range listing.Keys {
		if k.Name != aikeys.None {
			named++
		}
	}
	if listing.DefaultProvider != "" {
		named++
	}
	places := 0 // as many as there are, when it is known how many are taken
	if limitErr == nil && stateErr == nil {
		places = limits.MaxRunning
	}
	a.page(http.StatusOK, "overview", data{"Places": places, "People": len(users), "Disabled": disabled, "Instances": len(instances), "Unknown": stateErr != nil,
		"Running": running, "Free": max(limits.MaxRunning-len(running), 0), "Busy": busy, "Stopped": stopped, "NoHealth": healthErr != nil && len(running) > 0, "KeyCount": named, "KeysDown": keyErr != nil,
		"Notices": notices, "Problems": problems, "NotAllKnown": notAllKnown, "Disk": disk, "Log": tell(latest, users, instances)})
}

// justStarted reports whether an instance runs for so short a time that nobody can have asked it yet.
func (a *admin) justStarted(id string) bool {
	ctx, cancel := context.WithTimeout(a.r.Context(), 2*time.Second)
	defer cancel()
	status, err := a.manager.Status(ctx, id)
	if err != nil {
		return false
	}
	at, err := time.Parse(time.RFC3339, status.StartedAt)
	return err == nil && time.Since(at) < staleAfter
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
		if texts[j.Instance] == "" && j.State != store.JobRetrying { // the oldest runs, the others wait
			texts[j.Instance] = cmp.Or(map[string]string{"backup": "Backing up", "stop": "Stopping", "restart": "Restarting", "delete": "Deleting"}[j.Action], j.Action)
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

// moment is a time as the pages show it. The script changes it to the reader's time zone, and needs to know from Show
// what kind of text it is: a "clock", a "date" or a "day", or "" for one that is the same everywhere.
type moment struct{ At, Text, Show string }

func (m moment) UTC() string { return when(m.At) + " UTC" }

func agoMoment(at string) moment {
	m := moment{At: at, Text: ago(at)}
	if date, dated := strings.CutPrefix(m.Text, "on "); dated {
		m.Text, m.Show = date, "date"
	}
	return m
}

// lasting is how long something has been going on.
func lasting(at string) moment {
	m := agoMoment(at)
	if m.Text = strings.TrimSuffix(m.Text, " ago"); m.Text == "just now" {
		m.Text = "less than a minute"
	}
	return m
}

func clock(at string) moment { return moment{at, when(at), "clock"} }

func day(at string) moment {
	t, _ := time.Parse(time.RFC3339, at) // checked by who has it
	return moment{at, t.UTC().Format("2 Jan"), "day"}
}

// ended says in a few words how an action went, or nothing while it goes on.
func ended(j store.Job) string {
	switch j.State {
	case store.JobDone:
		return map[string]string{"backup": "Backup done", "stop": "Stopped", "restart": "Restart done", "delete": "Deleted"}[j.Action]
	case store.JobFailed, store.JobRetrying:
		return strings.ToUpper(j.Action[:1]) + j.Action[1:] + " failed"
	}
	return ""
}

// line is an audit entry in words. The entry itself is what was recorded.
type line struct {
	store.Entry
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
	"user rename":                           "renamed {u}",
	"user delete":                           "deleted the user {u}",
	"member add admin=true":                 "made {u} an Admin of {i}",
	"member add admin=false":                "made {u} a User of {i}",
	"member remove":                         "removed {u} from {i}",
	"instance create":                       "created {i}",
	"instance rename":                       "renamed {i}",
	"instance delete":                       "deleted {i}",
	"instance stop":                         "stopped {i}",
	"instance restart":                      "restarted {i}",
	"instance backup":                       "backed up {i}",
	"instance keep-running true":            "turned keep running on for {i}",
	"instance keep-running false":           "turned keep running off for {i}",
	"instance limited-users true":           "limited the rights of users in {i}",
	"instance limited-users false":          "gave the users in {i} their full rights back",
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
	for _, verb := range []string{"create", "replace", "delete"} {
		if key, ok := strings.CutPrefix(action, "key "+verb+" "); ok {
			return verb + "d the AI key " + key
		}
		if key, ok := strings.CutPrefix(action, "key try "+verb+" "); ok {
			return "tried to " + verb + " the AI key " + key
		}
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
		person := func(name string, gone bool) piece {
			if display, ok := people[name]; ok && !gone {
				return piece{Text: display, Href: personHref(name)}
			}
			return piece{Text: name}
		}
		about := map[string]piece{}
		instance, user := e.Target, e.Target
		if strings.HasPrefix(e.Action, "member ") {
			instance, user, _ = strings.Cut(e.Target, " ")
		}
		about["{u}"], about["{i}"] = person(user, e.UserGone), piece{Text: instance}
		if name, ok := places[instance]; ok {
			about["{i}"] = piece{Text: name, Href: instanceHref(instance)}
		}
		var what []piece
		text := inWords(e.Action)
		at := 0
		for _, m := range blank.FindAllStringIndex(text, -1) {
			what = append(what, piece{Text: text[at:m[0]]}, about[text[m[0]:m[1]]])
			at = m[1]
		}
		what = append(what, piece{Text: text[at:]})
		who := person(e.Actor, e.ActorGone)
		// A person may have the user name edge. Then it is not always known who it was.
		_, taken := people["edge"]
		taken = taken || e.ActorGone // a deleted user edge
		switch {
		case e.Actor == "command line":
			who = piece{Text: "Someone on the server", Tag: "command"}
		case e.Actor == "edge" && (!taken || e.Action == "start" || strings.HasPrefix(e.Action, "stop ") || e.Action == "sessions ended by provider"):
			who = piece{Text: "AgentRuntime", Tag: "system"}
		case e.Actor == "edge" && (e.Action == "instance create" || e.Action == "member add admin=true"):
			who = piece{Text: "edge"}
		}
		lines[n] = line{e, who, what}
	}
	return lines
}
