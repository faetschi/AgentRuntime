package edge

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/faetschi/agentruntime/internal/actions"
	"github.com/faetschi/agentruntime/internal/aikeys"
	"github.com/faetschi/agentruntime/internal/managerapi"
	"github.com/faetschi/agentruntime/internal/store"
)

// keyAdmin is the part of aikeys.Client that edge uses. A real key passes through edge only on its way in, to Save.
type keyAdmin interface {
	List(ctx context.Context) (aikeys.Listing, error)
	Assign(ctx context.Context, instance, key string) (reopen bool, err error)
	Save(ctx context.Context, name string, k aikeys.Key, replace bool) error
	Remove(ctx context.Context, name string, inUse []string) error
}

const auditPage = 50

// admin is one request of a platform admin.
type admin struct {
	*edge
	w  http.ResponseWriter
	r  *http.Request
	me store.User
	db *store.Store // logs changes as me

	api bool // answers with JSON, see api.go
}

type data map[string]any

// What a redirect may say was done. Only these, so a link can't put words on the page.
var done = map[string]string{
	"created":          "Created.",
	"saved":            "Saved.",
	"added":            "Added.",
	"removed":          "Removed.",
	"released":         "Key assignment released.",
	"restarts":         "Disabled. Their running instances are restarting, see each instance.",
	"enabled":          "Enabled.",
	"disabled":         "Disabled.",
	"password":         "New password set. They are logged out.",
	"deleted":          "Deleted.",
	"deleted-restarts": "Deleted. Their running instances are restarting, see each instance.",
	"started":          "Started. It goes on if you close this page.",
	"assigned":         "Key assigned.",
	"reopen":           "Key assigned. If the instance is running, stop it and open it again, so it shows the right models.",

	"replaced":   "Key replaced. If you changed the provider or what it may use, stop its running instances and open them again.",
	"keydeleted": "Key deleted. Instances that used it have no company key now. Assign another one, or let an Admin of the instance add a plan in it. Then stop the running ones and open them again.",
}

// adminHandler serves /admin. Anyone but an enabled platform admin, checked on every request, sees an unknown page.
func (e *edge) adminHandler() http.Handler {
	mux := http.NewServeMux()
	type key struct{}
	serve := func(pattern string, api bool, f func(*admin)) {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			me := r.Context().Value(key{}).(store.User)
			f(&admin{e, w, r, me, e.store.As(me.Name), api})
		})
	}
	handle := func(pattern string, f func(*admin)) { serve(pattern, false, f) }
	// A change to an instance, for the form and for the script: one handler, so one set of rules.
	change := func(path string, f func(*admin)) {
		handle("POST /admin/instances/{id}/"+path, f)
		serve("POST "+apiPath+"instances/{id}/"+path, true, f)
	}
	serve("GET "+apiPath+"instances/{id}", true, (*admin).instanceJSON)
	handle("GET /admin", (*admin).overview)
	handle("GET /admin/people", (*admin).people)
	handle("GET /admin/new-person", func(a *admin) { a.newPerson(http.StatusOK, "") })
	handle("POST /admin/people", (*admin).createPerson)
	handle("GET /admin/people/{name}", func(a *admin) { a.person(http.StatusOK, nil) })
	handle("GET /admin/people/{name}/disable", (*admin).confirmDisable)
	handle("POST /admin/people/{name}/disable", (*admin).disable)
	handle("POST /admin/people/{name}/enable", (*admin).enable)
	handle("POST /admin/people/{name}/rename", (*admin).renamePerson)
	handle("GET /admin/people/{name}/delete", func(a *admin) { a.confirmDeletePerson(http.StatusOK, "") })
	handle("POST /admin/people/{name}/delete", (*admin).deletePerson)
	handle("POST /admin/people/{name}/password", (*admin).password)
	handle("POST /admin/people/{name}/instances", (*admin).join)
	handle("GET /admin/instances", (*admin).instanceList)
	handle("GET /admin/new-instance", func(a *admin) { a.newInstance(http.StatusOK, "") })
	handle("POST /admin/instances", (*admin).createInstance)
	handle("GET /admin/instances/{id}", (*admin).instance)
	change("rename", (*admin).rename)
	change("members", (*admin).setMember)
	handle("GET /admin/instances/{id}/members/{name}/remove", (*admin).confirmRemove)
	change("members/{name}/remove", (*admin).removeMember)
	change("stop", func(a *admin) { a.long("stop") })
	change("backup", func(a *admin) { a.long("backup") })
	change("keep-running", (*admin).keepRunning)
	handle("GET /admin/instances/{id}/delete", func(a *admin) { a.confirmDelete(http.StatusOK, "") })
	change("delete", (*admin).delete)
	change("key", func(a *admin) {
		id := a.r.PathValue("id")
		a.assign(id, "/admin/instances/"+id, func(message string) {
			a.instanceError(http.StatusBadRequest, "key", message)
		})
	})
	handle("GET /admin/keys", func(a *admin) { a.keys(http.StatusOK, "") })
	handle("POST /admin/keys", func(a *admin) {
		a.assign(a.r.PostFormValue("instance"), "/admin/keys", func(message string) { a.keys(http.StatusBadRequest, message) })
	})
	handle("GET /admin/new-key", func(a *admin) { a.newKey(http.StatusOK, "") })
	handle("POST /admin/new-key", func(a *admin) { a.setKey(false, a.newKey) })
	handle("GET /admin/keys/{name}/replace", func(a *admin) { a.replaceKey(http.StatusOK, "") })
	handle("POST /admin/keys/{name}/replace", func(a *admin) { a.setKey(true, a.replaceKey) })
	handle("GET /admin/keys/{name}/delete", func(a *admin) { a.confirmDeleteKey(http.StatusOK, "") })
	handle("POST /admin/keys/{name}/delete", (*admin).deleteKey)
	handle("GET /admin/audit", (*admin).audit)
	mux.HandleFunc("/", notFound)

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if u, ok := e.platformAdmin(w, r); ok {
			mux.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), key{}, u)))
		}
	})
}

// platformAdmin is who sent the request, if they are a platform admin now, or ok false after answering.
func (e *edge) platformAdmin(w http.ResponseWriter, r *http.Request) (u store.User, ok bool) {
	var token string
	if c, err := r.Cookie(portalCookie); err == nil {
		token = c.Value
	}
	u, ok, err := e.store.PortalSession(token)
	if err != nil {
		fail(w, err)
		return u, false
	}
	if !ok || !u.Admin {
		notFound(w, r)
		return u, false
	}
	return u, true
}

func notFound(w http.ResponseWriter, _ *http.Request) {
	render(w, http.StatusNotFound, "error", "Page not found")
}

func (a *admin) page(status int, name string, d data) {
	if a.api {
		a.answer(status, outcome{Error: d.text("Error"), Ask: d.texts("Warnings")})
		return
	}
	d["Done"] = done[a.r.URL.Query().Get("done")]
	d["F"] = a.r.PostForm // what was typed; templates never put a password back
	d["Me"] = a.me
	section, _, _ := strings.Cut(strings.TrimPrefix(strings.TrimPrefix(a.r.URL.Path, "/admin"), "/"), "/")
	d["Section"] = section
	render(a.w, status, name, d)
}

func (a *admin) to(path, what string) {
	if a.api {
		a.answer(http.StatusOK, outcome{Done: done[what]})
		return
	}
	http.Redirect(a.w, a.r, path+"?done="+what, http.StatusSeeOther)
}

// sentence makes an error read as one.
func sentence(err error) string {
	s := err.Error()
	return strings.ToUpper(s[:1]) + s[1:] + "."
}

const unknownState = "unknown"

// listStates asks the manager, once, for every container of an instance, also of deleted ones.
func (e *edge) listStates(ctx context.Context) (map[string]managerapi.Status, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	all, err := e.manager.List(ctx)
	if err != nil {
		slog.Warn("reading instance states", "error", err)
		return nil, err
	}
	return all, nil
}

// states is how each of these instances is.
func (e *edge) states(ctx context.Context, instances []store.Instance) map[string]string {
	all, err := e.listStates(ctx)
	states := map[string]string{}
	for _, i := range instances {
		states[i.ID] = cmp.Or(all[i.ID].State, managerapi.Stopped)
		if err != nil {
			states[i.ID] = unknownState
		}
	}
	return states
}

// when makes a stored time easier to read.
func when(at string) string { return strings.NewReplacer("T", " ", "Z", "").Replace(at) }

// People.

type personRow struct {
	store.User
	In []store.Membership
}

// personGroup is a part of the list of people.
type personGroup struct {
	Title, Text string
	Rows        []personRow
}

func (a *admin) personRows() ([]personRow, error) {
	users, err1 := a.store.Users()
	memberships, err2 := a.store.Memberships()
	rows := make([]personRow, len(users))
	for n, u := range users {
		rows[n].User = u
		for _, m := range memberships {
			if m.User == u.Name {
				rows[n].In = append(rows[n].In, m)
			}
		}
	}
	return rows, errors.Join(err1, err2)
}

func (a *admin) people() {
	rows, err := a.personRows()
	if err != nil {
		fail(a.w, err)
		return
	}
	q := strings.TrimSpace(a.r.URL.Query().Get("q"))
	if low := strings.ToLower(q); low != "" {
		rows = slices.DeleteFunc(rows, func(p personRow) bool {
			return !strings.Contains(p.Name, low) && !strings.Contains(strings.ToLower(p.Display), low)
		})
	}
	slices.SortStableFunc(rows, func(a, b personRow) int {
		return strings.Compare(strings.ToLower(a.Display), strings.ToLower(b.Display))
	})
	groups := []personGroup{{Title: "In no instance yet", Text: "They can log in, but see nothing until you add them to one."}, {Title: "Can log in"},
		{Title: "No way to log in", Text: "Their way to log in is turned off on the server, or their company account is from another provider."}, {Title: "Disabled", Text: "They can't log in."}}
	for _, p := range rows {
		n := 1
		if p.Disabled {
			n = 3
		} else if a.loginOff(p.User) != "" {
			n = 2
		} else if len(p.In) == 0 && !p.Admin {
			n = 0
		}
		groups[n].Rows = append(groups[n].Rows, p)
	}
	instances, err := a.store.Instances()
	if err != nil {
		fail(a.w, err)
		return
	}
	a.page(http.StatusOK, "people", data{"Q": q, "Found": len(rows), "Groups": groups, "Names": instanceNames(instances)})
}

func (a *admin) newPerson(status int, message string) {
	a.page(status, "new-person", data{"Error": message, "LocalOff": a.localOff})
}

func (a *admin) createPerson() {
	name, password := strings.TrimSpace(a.r.PostFormValue("name")), a.r.PostFormValue("password")
	if password != a.r.PostFormValue("again") {
		a.newPerson(http.StatusBadRequest, "The two passwords differ.")
		return
	}
	if err := a.db.AddUser(name, a.r.PostFormValue("display"), password); err != nil {
		a.newPerson(http.StatusBadRequest, sentence(err))
		return
	}
	a.to("/admin/people/"+url.PathEscape(strings.ToLower(name)), "created")
}

// find is the person of the address, or ok false after answering.
func (a *admin) find() (p personRow, ok bool) {
	rows, err := a.personRows()
	if err != nil {
		fail(a.w, err)
		return p, false
	}
	n := slices.IndexFunc(rows, func(p personRow) bool { return p.Name == a.r.PathValue("name") })
	if n < 0 {
		notFound(a.w, a.r)
		return p, false
	}
	return rows[n], true
}

func (a *admin) person(status int, errs map[string]string) {
	p, ok := a.find()
	if !ok {
		return
	}
	others, err := a.store.Instances()
	if err != nil {
		fail(a.w, err)
		return
	}
	names := instanceNames(others)
	others = slices.DeleteFunc(byName(others), func(i store.Instance) bool {
		return slices.ContainsFunc(p.In, func(m store.Membership) bool { return m.Instance == i.ID })
	})
	a.page(status, "person", data{"P": p, "Others": others, "Self": p.Name == a.me.Name, "LoginOff": a.loginOff(p.User), "Err": errs, "Names": names})
}

// personError shows the person's page again with message next to one of its forms.
func (a *admin) personError(status int, form, message string) {
	a.person(status, map[string]string{form: message})
}

func (a *admin) toPerson(name, what string) { a.to("/admin/people/"+url.PathEscape(name), what) }

// lockouts says what nobody could do any more without user in instance, or in any instance when it is "".
func lockouts(all []store.Membership, user, instance string) (warnings []string) {
	for _, m := range all {
		if m.User != user || m.Disabled || instance != "" && m.Instance != instance {
			continue
		}
		members, admins := 0, 0
		for _, o := range all {
			if o.Instance == m.Instance && o.User != user && !o.Disabled {
				members++
				if o.Admin {
					admins++
				}
			}
		}
		switch {
		case members == 0:
			warnings = append(warnings, "Nobody else can open the instance "+m.Instance+".")
		case m.Admin && admins == 0:
			warnings = append(warnings, "The instance "+m.Instance+" will have no Admin.")
		}
	}
	return warnings
}

func (a *admin) confirmDisable() {
	p, ok := a.find()
	if !ok {
		return
	}
	all, err := a.store.Memberships()
	if err != nil {
		fail(a.w, err)
		return
	}
	warnings := lockouts(all, p.Name, "")
	if p.Admin {
		warnings = append(warnings, p.Name+" is a platform admin. Only the command line can enable them again.")
	}
	a.page(http.StatusOK, "disable", data{"P": p, "Self": p.Name == a.me.Name, "Warnings": warnings})
}

func (a *admin) disable() {
	p, ok := a.find()
	if !ok {
		return
	}
	if p.Name == a.me.Name {
		a.personError(http.StatusBadRequest, "state", "You can't disable yourself.")
		return
	}
	theirs, err := actions.Disable(a.db, p.Name)
	if err != nil {
		a.personError(http.StatusBadRequest, "state", sentence(err))
		return
	}
	what := "disabled"
	if a.r.PostFormValue("no-restart") == "" {
		for _, i := range theirs {
			if err := a.startJob(i.ID, "restart", a.me.Name, true, nil); err != nil {
				fail(a.w, err)
				return
			}
			what = "restarts"
		}
	}
	a.toPerson(p.Name, what)
}

// Changing a platform admin's login would let a stolen session make itself lasting, so enable and password leave
// that to the command line.

func (a *admin) enable() {
	p, ok := a.find()
	if !ok {
		return
	}
	if p.Admin {
		a.personError(http.StatusForbidden, "state", "A platform admin is enabled by command only.")
		return
	}
	if err := a.db.SetDisabled(p.Name, false); err != nil {
		a.personError(http.StatusBadRequest, "state", sentence(err))
		return
	}
	a.toPerson(p.Name, "enabled")
}

func (a *admin) password() {
	p, ok := a.find()
	if !ok {
		return
	}
	password := a.r.PostFormValue("password")
	switch {
	case p.Admin:
		a.personError(http.StatusForbidden, "password", "A platform admin's password is set by command only.")
	case password != a.r.PostFormValue("again"):
		a.personError(http.StatusBadRequest, "password", "The two passwords differ.")
	default:
		if err := a.db.SetPassword(p.Name, password); err != nil {
			a.personError(http.StatusBadRequest, "password", sentence(err))
			return
		}
		a.toPerson(p.Name, "password")
	}
}

func (a *admin) join() {
	p, ok := a.find()
	if !ok {
		return
	}
	if err := a.db.AddMember(a.r.PostFormValue("instance"), p.Name, a.r.PostFormValue("role") == "admin"); err != nil {
		a.personError(http.StatusBadRequest, "add", sentence(err))
		return
	}
	a.toPerson(p.Name, "added")
}

// Instances.

type instanceRow struct {
	store.Instance
	State, Key string
	Members    []store.Membership
	Disk       diskRow
	Job        string // what is being done with it now
}

// instanceGroup is a part of the list of instances: those in one state.
type instanceGroup struct {
	State string
	Rows  []instanceRow
}

// diskRow is an instance's disk use, its limit and who enforces that, in words.
type diskRow struct {
	Home, Tmp       size
	Limit, Enforced string
}

// size is how much there is, and the share of its limit in percent.
type size struct {
	Text    string
	Percent int
	Over    bool
}

func diskText(all map[string]managerapi.Usage, at time.Time, id string) diskRow {
	u, ok := all[id]
	switch {
	case at.IsZero():
		return diskRow{Home: size{Text: "not measured yet"}}
	case u.Skipped:
		return diskRow{Home: size{Text: "unknown"}}
	case !ok || u.Home == (managerapi.VolumeUsage{}): // no volume for its data
		return diskRow{Home: size{Text: "no data"}}
	}
	of := func(v managerapi.VolumeUsage) size {
		if v.Used < 0 {
			return size{Text: "unknown"}
		}
		s := size{Text: gb(v.Used), Percent: int(min(v.Share(), 1) * 100), Over: v.Share() > 1}
		if v.Limit > 0 && v.Files > v.FileLimit() {
			s.Text = fmt.Sprintf("%s in too many files (limit %d)", s.Text, v.FileLimit())
		}
		return s
	}
	row := diskRow{Home: of(u.Home), Tmp: of(u.Tmp)}
	if u.Home.Limit > 0 {
		row.Limit, row.Enforced = gb(u.Home.Limit), "not enforced"
		if u.Home.Enforced {
			row.Enforced = "enforced by the server"
		}
	}
	return row
}

// measuredAgo says how old the sizes are.
func measuredAgo(at time.Time) string {
	switch age := time.Since(at); {
	case at.IsZero():
		return "Disk use is being measured. Reload to see it."
	case age < 2*time.Minute:
		return "Disk use measured just now."
	default:
		return fmt.Sprintf("Disk use measured %d minutes ago. Reload to see a newer value.", int(age.Minutes()))
	}
}

// keyName is the key an instance uses, as the listing has it.
func keyName(l aikeys.Listing, err error, instance string) string {
	if err != nil {
		return "unknown"
	}
	for _, k := range l.Keys {
		if slices.Contains(k.Instances, instance) {
			return k.Name
		}
	}
	if l.DefaultProvider == "" {
		return aikeys.Default + " (not set)"
	}
	return aikeys.Default
}

func (a *admin) listKeys() (aikeys.Listing, error) {
	l, err := a.keyStore.List(a.r.Context())
	if err != nil {
		slog.Warn("listing AI keys", "error", err)
	}
	return l, err
}

func membersOf(all []store.Membership, instance string) (members []store.Membership) {
	for _, m := range all {
		if m.Instance == instance {
			members = append(members, m)
		}
	}
	return members
}

func (a *admin) instanceList() {
	instances, err1 := a.store.Instances()
	memberships, err2 := a.store.Memberships()
	users, err3 := a.store.Users()
	unfinished, err4 := a.store.UnfinishedJobs()
	if err := errors.Join(err1, err2, err3, err4); err != nil {
		fail(a.w, err)
		return
	}
	states := a.states(a.r.Context(), instances)
	listing, keyErr := a.listKeys()
	sizes, at := a.sizes(instances)
	doing := jobTexts(unfinished)
	groups := []instanceGroup{{State: unknownState}, {State: managerapi.Running}, {State: managerapi.Stopped}}
	for _, i := range byName(instances) {
		n := max(slices.IndexFunc(groups, func(g instanceGroup) bool { return g.State == states[i.ID] }), 0)
		groups[n].Rows = append(groups[n].Rows, instanceRow{i, states[i.ID], keyName(listing, keyErr, i.ID), membersOf(memberships, i.ID), diskText(sizes, at, i.ID), doing[i.ID]})
	}
	a.page(http.StatusOK, "instances", data{"Groups": groups, "Count": len(instances), "Names": displayNames(users), "Measured": measuredAgo(at)})
}

func (a *admin) newInstance(status int, message string) {
	a.page(status, "new-instance", data{"Error": message})
}

func (a *admin) createInstance() {
	id := strings.TrimSpace(a.r.PostFormValue("id"))
	err := a.db.CreateInstance(id, a.r.PostFormValue("name"), a.r.PostFormValue("reuse") != "")
	switch {
	case errors.Is(err, store.ErrUsedID):
		a.newInstance(http.StatusBadRequest, sentence(err)+` Choose another ID, or tick "Use an old ID again".`)
	case err != nil:
		a.newInstance(http.StatusBadRequest, sentence(err))
	default:
		a.to("/admin/instances/"+id, "created")
	}
}

// jobRow is a job with when it was, in words.
type jobRow struct {
	store.Job
	Ago string
}

// instanceView is what there is to show of an instance.
type instanceView struct {
	Row          instanceRow
	Deleted      bool // then only the jobs are known
	Jobs, Failed []jobRow
	Busy         bool
	Names        map[string]string
	Others       []store.User // who are not in it
	Memberships  []store.Membership
	Listing      aikeys.Listing
	KeyErr       error
	Measured     time.Time // when the disk was
}

// readInstance reads the instance of the address, or answers and returns ok false.
func (a *admin) readInstance() (v instanceView, ok bool) {
	id := a.r.PathValue("id")
	instances, err1 := a.store.Instances()
	jobs, err2 := a.store.Jobs(id)
	deleted, err3 := a.store.WasDeleted(id)
	memberships, err4 := a.store.Memberships()
	users, err5 := a.store.Users()
	unfinished, err6 := a.store.UnfinishedJobs()
	failures, _, err7 := a.failedJobs(instanceNames(instances))
	if err := errors.Join(err1, err2, err3, err4, err5, err6, err7); err != nil {
		fail(a.w, err)
		return v, false
	}
	for _, j := range jobs {
		v.Jobs = append(v.Jobs, jobRow{j, ago(j.At)})
	}
	for _, j := range failures {
		if j.Instance == id {
			v.Failed = append(v.Failed, jobRow{j, ago(j.At)})
		}
	}
	v.Busy = slices.ContainsFunc(jobs, func(j store.Job) bool { return j.State == store.JobWaiting || j.State == store.JobRunning })
	n := slices.IndexFunc(instances, func(i store.Instance) bool { return i.ID == id })
	if n < 0 {
		if !deleted {
			notFound(a.w, a.r)
			return v, false
		}
		v.Deleted = true
		return v, true
	}
	// A finished deletion was of an earlier instance with this ID. What it says to do would delete this one.
	v.Jobs = slices.DeleteFunc(v.Jobs, func(j jobRow) bool {
		return j.Action == "delete" && (j.State == store.JobDone || j.State == store.JobFailed)
	})
	v.Listing, v.KeyErr = a.listKeys()
	sizes, at := a.sizes(instances) // all of them: the measurement is shared with the list
	v.Measured, v.Memberships, v.Names = at, memberships, displayNames(users)
	v.Row = instanceRow{instances[n], a.states(a.r.Context(), instances[n:n+1])[id], keyName(v.Listing, v.KeyErr, id), membersOf(memberships, id),
		diskText(sizes, at, id), jobTexts(unfinished)[id]}
	v.Others = slices.DeleteFunc(users, func(u store.User) bool {
		return slices.ContainsFunc(v.Row.Members, func(m store.Membership) bool { return m.User == u.Name })
	})
	return v, true
}

func (a *admin) instancePage(status int, errs map[string]string) {
	v, ok := a.readInstance()
	if !ok {
		return
	}
	for n := range v.Jobs {
		v.Jobs[n].At = when(v.Jobs[n].At)
	}
	if v.Deleted {
		a.page(status, "deleted", data{"ID": a.r.PathValue("id"), "Jobs": v.Jobs, "Failed": v.Failed, "Busy": v.Busy})
		return
	}
	name := v.Row.Name
	if a.r.PostForm.Has("name") {
		name = a.r.PostForm.Get("name")
	}
	a.page(status, "instance", data{"I": v.Row, "Name": name, "Jobs": v.Jobs, "Failed": v.Failed, "Names": v.Names, "Host": a.host, "Idle": a.idleText(), "Busy": v.Busy, "Others": v.Others,
		"Keys": v.Listing.Keys, "KeysDown": v.KeyErr != nil, "Err": errs, "Measured": measuredAgo(v.Measured)})
}

func (a *admin) instanceError(status int, form, message string) {
	if a.api {
		a.answer(status, outcome{Error: message})
		return
	}
	a.instancePage(status, map[string]string{form: message})
}

// has answers 404 unless the instance of the address exists.
func (a *admin) has() (id string, ok bool) {
	id = a.r.PathValue("id")
	if err := a.store.HasInstance(id); err != nil {
		notFound(a.w, a.r)
		return id, false
	}
	return id, true
}

func (a *admin) rename() {
	id, ok := a.has()
	if !ok {
		return
	}
	if err := a.db.RenameInstance(id, a.r.PostFormValue("name")); err != nil {
		a.instanceError(http.StatusBadRequest, "rename", sentence(err))
		return
	}
	a.to("/admin/instances/"+id, "saved")
}

// setMember adds a member or changes their role.
func (a *admin) setMember() {
	id, ok := a.has()
	if !ok {
		return
	}
	user, makeAdmin := a.r.PostFormValue("user"), a.r.PostFormValue("role") == "admin"
	all, err := a.store.Memberships()
	if err != nil {
		fail(a.w, err)
		return
	}
	lastAdmin := slices.ContainsFunc(all, func(m store.Membership) bool { return m.Instance == id && m.User == user && m.Admin }) &&
		!slices.ContainsFunc(all, func(m store.Membership) bool { return m.Instance == id && m.User != user && m.Admin && !m.Disabled })
	if !makeAdmin && lastAdmin && a.r.PostFormValue("confirm") == "" {
		a.page(http.StatusOK, "demote", data{"ID": id, "User": user,
			"Warnings": []string{"The instance " + id + " will have no Admin."}})
		return
	}
	if err := a.db.AddMember(id, user, makeAdmin); err != nil {
		a.instanceError(http.StatusBadRequest, "member", sentence(err))
		return
	}
	a.to("/admin/instances/"+id, "saved")
}

func (a *admin) confirmRemove() {
	id, ok := a.has()
	if !ok {
		return
	}
	all, err := a.store.Memberships()
	if err != nil {
		fail(a.w, err)
		return
	}
	name := a.r.PathValue("name")
	if !slices.ContainsFunc(all, func(m store.Membership) bool { return m.Instance == id && m.User == name }) {
		notFound(a.w, a.r)
		return
	}
	a.page(http.StatusOK, "remove", data{"ID": id, "User": name, "From": a.r.URL.Query().Get("from"), "Warnings": lockouts(all, name, id)})
}

func (a *admin) removeMember() {
	id, ok := a.has()
	if !ok {
		return
	}
	name := a.r.PathValue("name")
	if err := a.db.RemoveMember(id, name); err != nil {
		a.instanceError(http.StatusBadRequest, "member", sentence(err))
		return
	}
	if a.r.PostFormValue("no-restart") == "" {
		if err := a.startJob(id, "restart", a.me.Name, true, nil); err != nil {
			fail(a.w, err)
			return
		}
	}
	if a.r.PostFormValue("from") == "person" {
		a.toPerson(name, "removed")
		return
	}
	a.to("/admin/instances/"+id, "removed")
}

// long starts a stop or a backup.
func (a *admin) long(action string) {
	id, ok := a.has()
	if !ok {
		return
	}
	if err := a.startJob(id, action, a.me.Name, false, nil); err != nil {
		a.instanceError(http.StatusConflict, "job", sentence(err))
		return
	}
	a.to("/admin/instances/"+id, "started")
}

func (a *admin) keepRunning() {
	id, ok := a.has()
	if !ok {
		return
	}
	on := a.r.PostFormValue("on")
	if on != "on" && on != "off" {
		a.instanceError(http.StatusBadRequest, "job", "Choose on or off.")
		return
	}
	if err := a.db.SetKeepRunning(id, on == "on"); err != nil {
		a.instanceError(http.StatusBadRequest, "job", sentence(err))
		return
	}
	a.to("/admin/instances/"+id, "saved")
}

// deletable reports whether the instance exists, or was deleted and may still need its container removed.
func (a *admin) deletable() (id string, ok bool) {
	id = a.r.PathValue("id")
	deleted, err := a.store.WasDeleted(id)
	if err != nil {
		fail(a.w, err)
		return id, false
	}
	if !deleted && a.store.HasInstance(id) != nil {
		notFound(a.w, a.r)
		return id, false
	}
	return id, true
}

func (a *admin) confirmDelete(status int, message string) {
	if id, ok := a.deletable(); ok {
		a.page(status, "delete", data{"ID": id, "Error": message})
	}
}

func (a *admin) delete() {
	id, ok := a.deletable()
	if !ok {
		return
	}
	if strings.TrimSpace(a.r.PostFormValue("confirm")) != id {
		a.confirmDelete(http.StatusBadRequest, "Type "+id+" to confirm.")
		return
	}
	if err := a.startJob(id, "delete", a.me.Name, false, func() error { return actions.Forget(a.db, id) }); err != nil {
		a.confirmDelete(http.StatusConflict, sentence(err))
		return
	}
	a.to("/admin/instances/"+id, "started")
}

// AI keys.

func (a *admin) keys(status int, message string) {
	instances, err := a.store.Instances()
	if err != nil {
		fail(a.w, err)
		return
	}
	listing, keyErr := a.listKeys()
	a.page(status, "keys", data{"Listing": listing, "KeysDown": keyErr != nil, "Instances": byName(instances), "Known": instanceNames(instances), "Error": message})
}

func (a *admin) assign(instance, back string, refuse func(string)) {
	key := cmp.Or(a.r.PostFormValue("key"), aikeys.Default)
	// An instance that no longer exists can only have its assignment released.
	missing := a.store.HasInstance(instance)
	if missing != nil && key != aikeys.Default {
		refuse(sentence(missing))
		return
	}
	reopen, err := a.keyStore.Assign(a.r.Context(), instance, key)
	if err != nil {
		refuse(sentence(err))
		return
	}
	if err := a.db.Record("key assign "+key, instance); err != nil {
		fail(a.w, err)
		return
	}
	what := "assigned"
	if missing != nil {
		what = "released"
	} else if reopen {
		what = "reopen"
	}
	a.to(back, what)
}

// Audit log.

func (a *admin) audit() {
	q := a.r.URL.Query()
	person, instance := strings.ToLower(strings.TrimSpace(q.Get("person"))), strings.TrimSpace(q.Get("instance"))
	n, _ := strconv.Atoi(q.Get("page"))
	n = min(max(n, 1), 1_000_000)
	lines, err1 := a.store.AuditEntries(person, instance, (n-1)*auditPage, auditPage+1)
	users, err2 := a.store.Users()
	instances, err3 := a.store.Instances()
	if err := errors.Join(err1, err2, err3); err != nil {
		fail(a.w, err)
		return
	}
	link := func(page int) string {
		return "/admin/audit?" + url.Values{"person": {person}, "instance": {instance}, "page": {strconv.Itoa(page)}}.Encode()
	}
	d := data{"Person": person, "Instance": instance, "Users": users, "Instances": instances, "Page": n}
	if len(lines) > auditPage {
		lines, d["Older"] = lines[:auditPage], link(n+1)
	}
	if n > 1 {
		d["Newer"] = link(n - 1)
	}
	d["Log"] = tell(lines, users, instances)
	a.page(http.StatusOK, "audit", d)
}
