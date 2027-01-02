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
	"keydeleted": "Key deleted. Instances that used it have no company key now. Assign another one, or let someone in the instance add a plan in it. Then stop the running ones and open them again.",
}

// adminHandler serves /admin. Who is logged in and no platform admin, checked on every request, sees an unknown page.
func (e *edge) adminHandler() http.Handler {
	mux := http.NewServeMux()
	type key struct{}
	handle := func(pattern string, f func(*admin)) {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			me := r.Context().Value(key{}).(store.User)
			f(&admin{e, w, r, me, e.store.As(me.Name)})
		})
	}
	handle("GET /admin", (*admin).overview)
	handle("GET /admin/people", (*admin).people)
	handle("GET /admin/new-person", func(a *admin) { a.newPerson(http.StatusOK, "", nil) })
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
	handle("GET /admin/new-instance", func(a *admin) { a.newInstance(http.StatusOK, "", nil) })
	handle("POST /admin/instances", (*admin).createInstance)
	handle("GET /admin/instances/{id}", func(a *admin) { a.instancePage(http.StatusOK, nil) })
	handle("POST /admin/instances/{id}/rename", (*admin).rename)
	handle("POST /admin/instances/{id}/members", (*admin).setMember)
	handle("GET /admin/instances/{id}/members/{name}/remove", (*admin).confirmRemove)
	handle("POST /admin/instances/{id}/members/{name}/remove", (*admin).removeMember)
	handle("GET /admin/instances/{id}/stop", func(a *admin) { a.confirmLong("stop", "Stop") })
	handle("GET /admin/instances/{id}/backup", func(a *admin) { a.confirmLong("backup", "Back up") })
	handle("POST /admin/instances/{id}/stop", func(a *admin) { a.long("stop") })
	handle("POST /admin/instances/{id}/backup", func(a *admin) { a.long("backup") })
	handle("POST /admin/instances/{id}/keep-running", (*admin).keepRunning)
	handle("POST /admin/instances/{id}/limited-users", (*admin).limitedUsers)
	handle("GET /admin/instances/{id}/delete", func(a *admin) { a.confirmDelete(http.StatusOK, "") })
	handle("POST /admin/instances/{id}/delete", (*admin).delete)
	handle("POST /admin/instances/{id}/key", func(a *admin) {
		id := a.r.PathValue("id")
		a.assign(id, "/admin/instances/"+id, func(message string) {
			a.instancePage(http.StatusBadRequest, map[string]string{"key": message})
		})
	})
	handle("GET /admin/keys", func(a *admin) { a.keys(http.StatusOK, "") })
	handle("POST /admin/keys", func(a *admin) {
		a.assign(a.r.PostFormValue("instance"), "/admin/keys", func(message string) { a.keys(http.StatusBadRequest, message) })
	})
	handle("GET /admin/new-key", func(a *admin) { a.newKey(http.StatusOK, "") })
	handle("POST /admin/new-key", func(a *admin) { a.setKey(false, a.newKey) })
	handle("GET /admin/keys/{name}", func(a *admin) { a.keyPage(http.StatusOK, "") })
	handle("POST /admin/keys/{name}/instances", func(a *admin) {
		a.r.PostFormValue("") // parses the form
		a.r.PostForm.Set("key", a.r.PathValue("name"))
		a.r.Form.Set("key", a.r.PathValue("name"))
		a.assign(a.r.PostFormValue("instance"), "/admin/keys/"+a.r.PathValue("name"), func(message string) { a.keyPage(http.StatusBadRequest, message) })
	})
	handle("GET /admin/keys/{name}/replace", func(a *admin) { a.replaceKey(http.StatusOK, "") })
	handle("POST /admin/keys/{name}/replace", func(a *admin) { a.setKey(true, a.replaceKey) })
	handle("GET /admin/keys/{name}/delete", func(a *admin) { a.confirmDeleteKey(http.StatusOK, "") })
	handle("POST /admin/keys/{name}/delete", (*admin).deleteKey)
	handle("GET /admin/audit", (*admin).audit)
	handle("GET /admin/help", func(a *admin) { a.page(http.StatusOK, "help", data{"Idle": a.idleText()}) })
	handle("POST /admin/check", (*admin).checkField)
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
	if !ok {
		const lost = "You were logged out, so this was not saved. Log in and do it again."
		a := &admin{edge: e, w: w, r: r}
		switch {
		case r.Method != http.MethodPost:
			e.loginPage(w, http.StatusUnauthorized, "")
		case a.scripted():
			a.answer(http.StatusUnauthorized, reply{Error: lost})
		default:
			e.loginPage(w, http.StatusUnauthorized, lost)
		}
		return u, false
	}
	if !u.Admin {
		notFound(w, r)
		return u, false
	}
	return u, true
}

func notFound(w http.ResponseWriter, _ *http.Request) {
	render(w, http.StatusNotFound, "error", "Page not found")
}

func (a *admin) page(status int, name string, d data) {
	if a.scripted() && status >= 400 {
		message, _ := d["Error"].(string)
		if errs, _ := d["Err"].(map[string]string); message == "" {
			for _, message = range errs { // there is one
				break
			}
		}
		a.answer(status, reply{Error: message})
		return
	}
	d["Done"] = done[a.r.URL.Query().Get("done")]
	d["F"] = a.r.PostForm // what was typed; templates never put a password back
	d["Me"] = a.me
	d["Euros"] = a.euros
	section, _, _ := strings.Cut(strings.TrimPrefix(strings.TrimPrefix(a.r.URL.Path, "/admin"), "/"), "/")
	d["Section"] = section
	// The pages that show what goes on, so the script keeps them up to date.
	d["Live"] = slices.Contains([]string{"overview", "instances", "instance", "deleted", "keys", "key-page"}, name) && status == http.StatusOK
	// The script is ours, asks only this server, and is on no page but these.
	a.w.Header().Set("Content-Security-Policy", a.csp("'self'; connect-src 'self'"))
	render(a.w, status, name, d)
}

func (a *admin) to(path, what string) {
	if a.scripted() {
		a.answer(http.StatusOK, reply{Done: what, Message: done[what]})
		return
	}
	http.Redirect(a.w, a.r, path+"?done="+what, http.StatusSeeOther)
}

// sentence makes an error read as one.
func sentence(err error) string {
	s := []rune(err.Error())
	return strings.ToUpper(string(s[:1])) + string(s[1:]) + "."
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
	In   []store.Membership
	Off  string // why they can't log in though they are enabled
	Menu menu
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
	// Who waits for something comes first, and who can't come in last.
	order := func(p personRow) int {
		switch {
		case p.Disabled:
			return 3
		case p.Off != "":
			return 2
		case len(p.In) == 0 && !p.Admin:
			return 0
		}
		return 1
	}
	for n := range rows {
		p := &rows[n]
		p.Off = a.loginOff(p.User)
		at := personHref(p.Name)
		p.Menu = menu{About: p.Display}.Item("pencil", at, "Edit")
		if !p.Company && !p.Admin {
			p.Menu = p.Menu.Item("lock", at+"#password", "New password")
		}
		if !p.Disabled && p.Name != a.me.Name {
			p.Menu = p.Menu.Asks("user-x", at+"/disable", "Disable")
		}
		if !p.Admin {
			p.Menu = p.Menu.Grave("trash-2", at+"/delete", "Delete person")
		}
	}
	slices.SortStableFunc(rows, func(a, b personRow) int { return order(a) - order(b) })
	instances, err := a.store.Instances()
	if err != nil {
		fail(a.w, err)
		return
	}
	a.page(http.StatusOK, "people", data{"Q": q, "Rows": rows, "Names": instanceNames(instances)})
}

func (a *admin) newPerson(status int, message string, wrong map[string]fieldCheck) {
	a.page(status, "new-person", data{"Error": message, "Wrong": wrong, "LocalOff": a.localOff, "Min": store.MinPassword, "Max": store.MaxPassword})
}

func (a *admin) createPerson() {
	name, display, password := strings.TrimSpace(a.r.PostFormValue("name")), a.r.PostFormValue("display"), a.r.PostFormValue("password")
	wrong, err := a.wrong("user", name, "display", display)
	if err != nil {
		fail(a.w, err)
		return
	}
	if password != a.r.PostFormValue("again") {
		wrong["again"] = fieldCheck{Message: "The two passwords differ."}
	}
	if len(wrong) > 0 {
		a.newPerson(http.StatusBadRequest, "", wrong)
		return
	}
	if err := a.db.AddUser(name, display, password); err != nil {
		// Someone else, or a form sent twice, may have taken the name since it was checked.
		if wrong, _ = a.wrong("user", name); len(wrong) == 0 {
			wrong = map[string]fieldCheck{"password": {Message: sentence(err)}}
		}
		a.newPerson(http.StatusBadRequest, "", wrong)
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
	a.page(status, "person", data{"P": p, "Others": others, "Self": p.Name == a.me.Name, "LoginOff": a.loginOff(p.User), "Err": errs, "Names": names, "Min": store.MinPassword, "Max": store.MaxPassword})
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
	restarts, err := a.endAccess(func() ([]store.Job, error) { return a.db.Disable(p.Name, a.r.PostFormValue("no-restart") == "") })
	if err != nil {
		a.personError(http.StatusBadRequest, "state", sentence(err))
		return
	}
	what := "disabled"
	if restarts > 0 {
		what = "restarts"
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
	instances, err := a.store.Instances()
	if err != nil {
		fail(a.w, err)
		return
	}
	id, err := instanceNamed(instances, a.r.PostFormValue("instance"))
	if err == nil {
		err = a.db.AddMember(id, p.Name, a.r.PostFormValue("role") == "admin")
	}
	if err != nil {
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
	Health     health
	Menu       menu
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
	row := diskRow{Home: of(u.Home)}
	if u.Tmp.Used < 0 || u.Tmp.Used >= 1<<30/10 || of(u.Tmp).Near() || of(u.Tmp).Over { // hardly any is not worth a line
		row.Tmp = of(u.Tmp)
	}
	if u.Home.Limit > 0 {
		row.Limit, row.Enforced = limitText(u.Home.Limit), "not enforced"
		if u.Home.Enforced {
			row.Enforced = "enforced by the server"
		}
	}
	return row
}

// limitText is a limit, which is mostly a round number.
func limitText(bytes int64) string { return strings.Replace(gb(bytes), ".0 GB", " GB", 1) }

// lampOrder is how lists are sorted: what needs a look first, and what is stopped last.
var lampOrder = []string{"failed", "unknown", "warn", "busy", "unchecked", "running", "stopped"}

// diskHelp says what the limit does.
func (d diskRow) diskHelp() string {
	switch d.Enforced {
	case "":
		return ""
	case "not enforced":
		return "The limit is not enforced: writing more works, but if the server's disk runs low, an instance over its limit is stopped."
	}
	return "The limit is enforced by the server: writing more fails."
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

// measured is how much disk these instances use. A page that refreshes itself does not start a measurement: it could
// stay open for days.
func (a *admin) measured(instances []store.Instance) (map[string]managerapi.Usage, time.Time) {
	if a.r.Header.Get("X-Refresh") != "" {
		instances = nil
	}
	return a.sizes(instances)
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
	unfinished, err3 := a.store.UnfinishedJobs()
	if err := errors.Join(err1, err2, err3); err != nil {
		fail(a.w, err)
		return
	}
	q := strings.TrimSpace(a.r.URL.Query().Get("q"))
	total := len(instances)
	states, healths, healthErr := a.states(a.r.Context(), instances), map[string]managerapi.Health{}, error(nil)
	if total > 0 {
		healths, healthErr = a.healths(a.r.Context()) // the rows say what is not known
	}
	listing, keyErr := a.listKeys()
	sizes, at := a.measured(instances)
	doing := jobTexts(unfinished)
	var rows []instanceRow
	for _, i := range byName(instances) {
		if low := strings.ToLower(q); !strings.Contains(i.ID, low) && !strings.Contains(strings.ToLower(i.Name), low) {
			continue
		}
		disk := diskText(sizes, at, i.ID)
		m := menu{About: i.Name}.Item("pencil", instanceHref(i.ID), "Edit")
		if doing[i.ID] == "" {
			m = m.Asks("hard-drive-download", instanceHref(i.ID)+"/backup", "Back up")
			if states[i.ID] != managerapi.Stopped {
				m = m.Asks("square", instanceHref(i.ID)+"/stop", "Stop")
			}
		}
		rows = append(rows, instanceRow{i, states[i.ID], keyName(listing, keyErr, i.ID), membersOf(memberships, i.ID), disk,
			a.healthNow(i.ID, healthErr == nil, states[i.ID], doing[i.ID], healths[i.ID], disk), m.Grave("trash-2", instanceHref(i.ID)+"/delete", "Delete instance")})
	}
	slices.SortStableFunc(rows, func(a, b instanceRow) int {
		return slices.Index(lampOrder, a.Health.Kind) - slices.Index(lampOrder, b.Health.Kind)
	})
	a.page(http.StatusOK, "instances", data{"Rows": rows, "Count": total, "Q": q, "Measured": measuredAgo(at)})
}

func (a *admin) newInstance(status int, message string, wrong map[string]fieldCheck) {
	a.page(status, "new-instance", data{"Error": message, "Wrong": wrong, "Host": a.host})
}

func (a *admin) createInstance() {
	id, name, reuse := strings.TrimSpace(a.r.PostFormValue("id")), a.r.PostFormValue("name"), a.r.PostFormValue("reuse") != ""
	wrong, err := a.wrong("id", id, "name", name)
	if err != nil {
		fail(a.w, err)
		return
	}
	if reuse && wrong["id"].Old {
		delete(wrong, "id")
	}
	if len(wrong) > 0 {
		a.newInstance(http.StatusBadRequest, "", wrong)
		return
	}
	if err := a.db.CreateInstance(id, name, reuse); err != nil {
		a.newInstance(http.StatusBadRequest, "", map[string]fieldCheck{"id": {Message: sentence(err)}})
		return
	}
	a.to("/admin/instances/"+id, "created")
}

func (a *admin) instancePage(status int, errs map[string]string) {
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
		return
	}
	rows := slices.Clone(jobs)
	failed := slices.DeleteFunc(failures, func(j store.Job) bool { return j.Instance != id })
	busy := slices.ContainsFunc(jobs, func(j store.Job) bool { return j.State == store.JobWaiting || j.State == store.JobRunning })
	n := slices.IndexFunc(instances, func(i store.Instance) bool { return i.ID == id })
	if n < 0 {
		if !deleted {
			notFound(a.w, a.r)
			return
		}
		a.page(status, "deleted", data{"ID": id, "Jobs": rows, "Failed": failed, "Busy": busy})
		return
	}
	// A finished deletion was of an earlier instance with this ID. What it says to do would delete this one.
	rows = slices.DeleteFunc(rows, func(j store.Job) bool {
		return j.Action == "delete" && (j.State == store.JobDone || j.State == store.JobFailed)
	})
	listing, keyErr := a.listKeys()
	sizes, at := a.measured(instances) // all of them: the measurement is shared with the list
	state, disk := a.states(a.r.Context(), instances[n:n+1])[id], diskText(sizes, at, id)
	healths, healthErr := a.healths(a.r.Context()) // the page says what is not known
	row := instanceRow{Instance: instances[n], State: state, Key: keyName(listing, keyErr, id), Members: membersOf(memberships, id),
		Disk: disk, Health: a.healthNow(id, healthErr == nil, state, jobTexts(unfinished)[id], healths[id], disk)}
	// The key itself, if it has a page.
	var entry any
	note := "Its members use a plan of their own."
	if k := slices.IndexFunc(listing.Keys, func(k aikeys.Entry) bool { return k.Name == row.Key && k.Name != aikeys.None }); k >= 0 {
		entry = listing.Keys[k]
	} else if row.Key != aikeys.None {
		note = cmp.Or(listing.DefaultProvider, "Not set: there is no AI in this instance until you set a default key on the server or choose another one.")
	}
	names := displayNames(users)
	others := slices.DeleteFunc(users, func(u store.User) bool {
		return slices.ContainsFunc(row.Members, func(m store.Membership) bool { return m.User == u.Name })
	})
	a.page(status, "instance", data{"I": row, "Jobs": rows, "Failed": failed, "Names": names, "Host": a.host, "Idle": a.idleText(), "Busy": busy, "Others": others,
		"Keys": listing.Keys, "KeysDown": keyErr != nil, "KeyEntry": entry, "KeyNote": note, "Err": errs, "Measured": measuredAgo(at), "DiskHelp": disk.diskHelp()})
}

func (a *admin) instanceError(status int, form, message string) {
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
	makeAdmin := a.r.PostFormValue("role") == "admin"
	all, err1 := a.store.Memberships()
	users, err2 := a.store.Users()
	if err := errors.Join(err1, err2); err != nil {
		fail(a.w, err)
		return
	}
	user, err := userNamed(users, a.r.PostFormValue("user"))
	if err != nil {
		a.instanceError(http.StatusBadRequest, "member", sentence(err))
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
	a.page(http.StatusOK, "remove", data{"ID": id, "User": name, "From": a.r.URL.Query().Get("from"), "Warnings": lockouts(all, name, id),
		"Who": a.display(name), "Name": a.nameOf(id)})
}

func (a *admin) removeMember() {
	id, ok := a.has()
	if !ok {
		return
	}
	name := a.r.PathValue("name")
	if _, err := a.endAccess(func() ([]store.Job, error) {
		return a.db.RemoveMember(id, name, a.r.PostFormValue("no-restart") == "")
	}); err != nil {
		a.instanceError(http.StatusBadRequest, "member", sentence(err))
		return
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
	if err := a.startJob(id, action, a.me.Name, nil); err != nil {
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

// confirmLong asks before something that ends what runs in the instance.
func (a *admin) confirmLong(action, label string) {
	id, ok := a.has()
	if !ok {
		return
	}
	instances, err := a.store.Instances()
	if err != nil {
		fail(a.w, err)
		return
	}
	n := slices.IndexFunc(instances, func(i store.Instance) bool { return i.ID == id })
	a.page(http.StatusOK, "interrupt", data{"ID": id, "Name": a.nameOf(id), "Action": action, "Label": label, "KeepRunning": n >= 0 && instances[n].KeepRunning})
}

// display is the name people see of a user, or the user name if there is none to find.
func (a *admin) display(user string) string {
	users, _ := a.store.Users()
	return cmp.Or(displayNames(users)[user], user)
}

// nameOf is that of an instance, or the ID of one that is gone.
func (a *admin) nameOf(id string) string {
	instances, _ := a.store.Instances()
	return cmp.Or(instanceNames(instances)[id], id)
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
		a.page(status, "delete", data{"ID": id, "Name": a.nameOf(id), "Error": message})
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
	if err := a.startJob(id, "delete", a.me.Name, func() error { return actions.Forget(a.db, id) }); err != nil {
		a.confirmDelete(http.StatusConflict, sentence(err))
		return
	}
	a.to("/admin/instances/"+id, "started")
}

// AI keys.

// chip is an instance in a list of them.
type chip struct {
	ID, Name string
	Person   bool // it is one person's own
}

// keyRow is one key with who uses it. Lost are the instances that are gone.
type keyRow struct {
	aikeys.Entry
	Chips []chip
	Lost  []string
}

func (a *admin) keys(status int, message string) {
	instances, err1 := a.store.Instances()
	memberships, err2 := a.store.Memberships()
	if err := errors.Join(err1, err2); err != nil {
		fail(a.w, err)
		return
	}
	listing, keyErr := a.listKeys()
	own, names := owners(memberships), instanceNames(instances)
	var rows []keyRow
	gateway, assigned := false, map[string]bool{}
	for _, k := range listing.Keys {
		row := keyRow{Entry: k}
		for _, id := range k.Instances {
			assigned[id] = true
			if names[id] == "" {
				row.Lost = append(row.Lost, id)
			} else {
				row.Chips = append(row.Chips, chip{id, names[id], own[id] != ""})
			}
		}
		gateway = gateway || k.Provider == aikeys.Gateway
		rows = append(rows, row)
	}
	var others []chip
	for _, i := range byName(instances) {
		if !assigned[i.ID] {
			others = append(others, chip{i.ID, i.Name, own[i.ID] != ""})
		}
	}
	a.page(status, "keys", data{"Listing": listing, "Rows": rows, "Default": others, "Gateway": gateway, "KeysDown": keyErr != nil, "Error": message})
}

// keyTaker is the instance for what was typed. A person stands for the instance only they are in.
func (a *admin) keyTaker(typed string) (string, error) {
	instances, err1 := a.store.Instances()
	memberships, err2 := a.store.Memberships()
	users, err3 := a.store.Users()
	if err := errors.Join(err1, err2, err3); err != nil {
		return "", err
	}
	id, wrong := instanceNamed(instances, typed)
	if wrong == nil {
		return id, nil
	}
	user, err := userNamed(users, typed)
	if err != nil {
		return "", wrong
	}
	var theirs []string
	for id, owner := range owners(memberships) {
		if owner == user {
			theirs = append(theirs, id)
		}
	}
	if len(theirs) != 1 {
		return "", fmt.Errorf("%s has %s where nobody else is a member. Type the instance instead", typed, count(len(theirs), "instance", "instances"))
	}
	return theirs[0], nil
}

func (a *admin) assign(typed, back string, refuse func(string)) {
	key := cmp.Or(a.r.PostFormValue("key"), aikeys.Default)
	instance, missing := typed, a.store.HasInstance(typed)
	if missing != nil && key != aikeys.Default {
		// An instance that no longer exists can only have its assignment released. Anything else may be a name.
		var err error
		if instance, err = a.keyTaker(typed); err != nil {
			refuse(sentence(err))
			return
		}
		missing = nil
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
