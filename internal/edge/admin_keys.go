package edge

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"html/template"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/faetschi/agentruntime/internal/aikeys"
)

// Creating, replacing and deleting AI keys. A key passes through here once, on its way to egress. It must not get
// into a log, an error, a page, the audit log or a job.

// companyProof is how long after logging in a company user may set a key. They have no password here to ask for.
const companyProof = 10 * time.Minute

var _ = template.Must(pages.Parse(`
{{define "key-form"}}{{template "head" .Title}}{{template "admin" .}}
{{template "heading" ((heading .Title).Under .Back "AI keys")}}
{{template "err" .Error}}
<form method="post" action="{{.Action}}" class="plate form" autocomplete="off" data-checked>
{{if not .Key}}{{template "field" ((((field "name" "Name" "a-z, 0-9 and -. After the team or person, never the key itself").Is (.F.Get "name")).Wrong (index .Wrong "key").Message).Checked "key")}}{{end}}
<div class="field"><label for="f-provider">Provider</label><span class="pick">{{icon "activity"}}<select id="f-provider" name="provider">{{range .Providers}}<option{{if eq . $.Provider}} selected{{end}}>{{.}}</option>{{end}}</select>{{icon "chevron-down"}}</span></div>
{{template "field" (((field "use" "Gateway: what it may use" "anthropic, openai, google or <gateway provider>/<model>, with spaces between").Is .Use).NotNeeded)}}
{{template "field" ((field "secret" (or (and .Key "New key") "Key") "Never shown again. For the gateway, its virtual key").Secret "off")}}
{{if .Me.Company}}<p class="hint">This works for 10 minutes after you logged in. Later, log out and in again first.</p>{{else}}
{{template "field" ((field "password" "Your own password" "To make sure it is you").Secret "current-password")}}{{end}}
{{if .Key}}<p class="hint">It replaces the old key at once in every instance that uses {{.Key}}. If you change the provider or what it may use, stop the running ones and open them again: until then their AI may be refused.</p>{{end}}
{{if .Key}}{{template "buttons" (buttons "refresh-cw" "Replace key" .Back)}}{{else}}{{template "buttons" (buttons "plus" "Create key" .Back)}}{{end}}
</form>{{end}}

{{define "key-page"}}{{template "head" .Key.Name}}{{template "admin" .}}
<div class="head"><div>{{template "back" (to "/admin/keys" "AI keys")}}<h1>{{.Key.Name}}</h1><p class="sub">{{.Key.Provider}}{{range .Key.Use}} <span class="tag">{{.}}</span>{{end}}</p></div>
<div class="do"><a class="button quiet" href="/admin/keys/{{.Key.Name}}/replace">{{icon "refresh-cw"}}Replace key</a></div></div>
{{template "done" .Done}}{{template "err" .Error}}
<div class="cols"><div class="stack">
{{template "panel" (((panel "used" "Used by").Of (len .Key.Instances)).Help "teams and people" "A person's key is the key of their own instance, where nobody else is a member. In a team's instance the team's key pays, whoever uses it.")}}
{{if .Key.Instances}}<table class="users"><thead><tr><th scope="col">Name</th><th scope="col">AI key</th></tr></thead><tbody>{{range .Key.Instances}}<tr>
<td class="name" data-label="Name">{{if index $.Known .}}<a href="/admin/instances/{{.}}">{{index $.Known .}}</a>{{else}}{{.}} (no such instance){{end}}<small>{{if index $.Owners .}}Person{{else}}Team{{end}}</small></td>
<td data-label="AI key"><form method="post" action="/admin/instances/{{.}}/key" class="auto" autocomplete="off" data-auto="reload" data-page="/admin/keys/{{$.Key.Name}}">{{template "key" (keyChoice $.Keys $.Key.Name)}}<button class="quiet nojs">Save</button>{{template "sign"}}</form></td></tr>{{end}}</tbody></table>
{{else}}{{template "empty" (empty "box" "Nobody uses it yet" "")}}{{end}}
<form method="post" action="/admin/keys/{{.Key.Name}}/instances" class="add" autocomplete="off">{{template "finder" ((finder "instance" "Add a team or person" "places").Needed)}}<button>{{icon "plus"}}Add</button></form>
{{template "panelEnd"}}</div>
<div class="stack side">{{template "panel" (((panel "budget" "Budget").Help "budgets" "In money, in tokens or both: what is used up first stops the key. Only the AI gateway counts, and its amounts of money are estimates: the provider's bill counts. Budgets are changed on the gateway's own page, which is reachable on the server only.").Guide "` + gatewayGuide + `")}}
{{range budgets .Key $.Euros}}{{template "budget" .}}{{with .Rate}}<p class="hint">Converted from US dollars, {{.}}</p>{{end}}{{else}}<p class="hint">Not known: this key goes to {{.Key.Provider}} directly, not through the AI gateway.</p>{{end}}{{template "panelEnd"}}</div></div>
<p class="end"><a class="button grave" href="/admin/keys/{{.Key.Name}}/delete" data-ask>{{icon "trash-2"}}Delete key</a></p>
{{template "places" .}}{{end}}

{{define "delete-key"}}{{template "head" "Delete a key"}}{{template "admin" .}}
{{template "back" (to (printf "/admin/keys/%s" .Key.Name) .Key.Name)}}
{{template "err" .Error}}
{{template "ask" (ask (printf "/admin/keys/%s/delete" .Key.Name) (printf "Delete the key %s?" .Key.Name))}}
<ul>
{{template "ends" "It is gone here, but valid at the provider until you revoke it there"}}
{{if .Key.Instances}}<li class="ends">{{icon "x"}}<span>The AI stops in {{range $n, $id := .Key.Instances}}{{if $n}}, {{end}}<a href="/admin/instances/{{.}}">{{with index $.Known .}}{{.}}{{else}}{{.}} (no such instance){{end}}</a>{{end}}</span></li>
{{template "again" "They get no company key (none), as the default one could cost money. Give them another one or let someone in the instance add a plan, then stop the running ones and open them again"}}{{end}}
</ul>
<input type="hidden" name="users" value="{{.Users}}">
{{template "buttons" ((buttons "trash-2" "Delete key" (printf "/admin/keys/%s" .Key.Name)).Danger)}}
</form>{{end}}
`))

// namedKey is the key of the address, or ok false after answering.
func (a *admin) namedKey() (k aikeys.Entry, ok bool) {
	listing, err := a.listKeys()
	if err != nil {
		a.keys(http.StatusServiceUnavailable, "")
		return k, false
	}
	n := slices.IndexFunc(listing.Keys, func(k aikeys.Entry) bool { return k.Name == a.r.PathValue("name") && k.Name != aikeys.None })
	if n < 0 {
		notFound(a.w, a.r)
		return k, false
	}
	return listing.Keys[n], true
}

func (a *admin) newKey(status int, message string) {
	a.keyForm(status, message, aikeys.Entry{}, data{"Title": "New key", "Action": "/admin/new-key", "Back": "/admin/keys"})
}

func (a *admin) replaceKey(status int, message string) {
	if k, ok := a.namedKey(); ok {
		a.keyForm(status, message, k, data{"Title": "Replace " + k.Name, "Action": "/admin/keys/" + k.Name + "/replace", "Back": "/admin/keys/" + k.Name})
	}
}

func (a *admin) keyForm(status int, message string, k aikeys.Entry, d data) {
	d["Error"], d["Key"], d["Provider"], d["Use"] = message, k.Name, k.Provider, strings.Join(k.Use, " ")
	if a.r.PostForm.Has("provider") {
		d["Provider"], d["Use"] = a.r.PostForm.Get("provider"), a.r.PostForm.Get("use")
	}
	d["Providers"] = aikeys.Providers
	// Only once something was sent: a new form has no mistakes yet. The name is checked as at typing.
	wrong := map[string]fieldCheck{}
	if k.Name == "" && a.r.PostForm.Has("name") {
		if c, err := a.check("key", a.r.PostForm.Get("name")); err == nil {
			wrong["key"] = c
		}
	}
	d["Wrong"] = wrong
	a.page(status, "key-form", d)
}

// setKey creates the key of the form, or replaces the key of the address. refuse shows the form again.
func (a *admin) setKey(replace bool, refuse func(status int, message string)) {
	if err := a.r.ParseForm(); err != nil {
		refuse(http.StatusBadRequest, "That is too long, or not a form.")
		return
	}
	secret, password := strings.TrimSpace(a.r.PostForm.Get("secret")), a.r.PostForm.Get("password")
	// From here on nothing that shows the form can show them.
	for _, field := range []string{"secret", "password"} {
		a.r.PostForm.Del(field)
		a.r.Form.Del(field)
	}
	if status, message := a.prove(password); message != "" {
		refuse(status, message)
		return
	}
	name := a.r.PathValue("name")
	if !replace {
		name = strings.TrimSpace(a.r.PostForm.Get("name"))
	}
	k := aikeys.Key{Provider: a.r.PostForm.Get("provider"), Secret: secret, Use: strings.Fields(a.r.PostForm.Get("use"))}
	// Before anything is recorded: a wrong name could be a key in the wrong field.
	if err := aikeys.Valid(name, k); err != nil {
		refuse(http.StatusBadRequest, sentence(err))
		return
	}
	verb, what := "create ", "created"
	if replace {
		verb, what = "replace ", "replaced"
	}
	if !a.changeKey(verb+name, func(ctx context.Context) error { return a.keyStore.Save(ctx, name, k, replace) },
		func(message string) { refuse(http.StatusBadRequest, message) }) {
		return
	}
	a.to("/admin/keys", what)
}

// changeKey does what to a key, with a line in the audit log before and after: whatever happens in between, a changed
// key is never without one. ok is false after answering.
func (a *admin) changeKey(what string, do func(context.Context) error, refuse func(message string)) (ok bool) {
	// The form or the password check may have taken long. The role can be gone by now.
	if _, ok := a.platformAdmin(a.w, a.r); !ok {
		return false
	}
	if err := a.db.Record("key try "+what, ""); err != nil {
		fail(a.w, err)
		return false
	}
	// Not ended with the request, so that the outcome gets into the audit log.
	err := do(context.WithoutCancel(a.r.Context()))
	if errors.Is(err, aikeys.ErrNoAnswer) {
		a.keys(http.StatusServiceUnavailable, sentence(err))
		return false
	}
	if err != nil {
		refuse(sentence(err))
		return false
	}
	if err := a.db.Record("key "+what, ""); err != nil {
		fail(a.w, err)
		return false
	}
	return true
}

// prove checks that the admin is there, and not only their session. message is empty if so.
func (a *admin) prove(password string) (status int, message string) {
	if !a.me.Company {
		_, status, message = a.checkPassword(a.w, a.r, a.me.Name, password)
		if status == http.StatusUnauthorized {
			message = "That is not your password."
		}
		return status, message
	}
	c, err := a.r.Cookie(portalCookie)
	if err == nil {
		var recent bool
		if recent, err = a.store.LoggedInWithin(c.Value, companyProof); recent {
			return http.StatusOK, ""
		}
	}
	if err != nil {
		return http.StatusServiceUnavailable, tryAgain
	}
	return http.StatusUnauthorized, "You logged in more than 10 minutes ago. Log out, log in again, and come back here."
}

// fingerprint stands for a list of instances in a form, where many would not fit. It is empty for none.
func fingerprint(instances []string) string {
	if len(instances) == 0 {
		return ""
	}
	return fmt.Sprintf("%x", sha256.Sum256([]byte(strings.Join(instances, " "))))
}

// keyPage is one key: who uses it and what it has spent.
func (a *admin) keyPage(status int, message string) {
	k, ok := a.namedKey()
	if !ok {
		return
	}
	listing, _ := a.listKeys() // the key was just in it
	instances, err1 := a.store.Instances()
	memberships, err2 := a.store.Memberships()
	users, err3 := a.store.Users()
	if err := errors.Join(err1, err2, err3); err != nil {
		fail(a.w, err)
		return
	}
	a.page(status, "key-page", data{"Key": k, "Keys": listing.Keys, "Known": instanceNames(instances), "Owners": owners(memberships),
		"Instances": instances, "Users": users, "Error": message})
}

func (a *admin) confirmDeleteKey(status int, message string) {
	k, ok := a.namedKey()
	if !ok {
		return
	}
	instances, err := a.store.Instances()
	if err != nil {
		fail(a.w, err)
		return
	}
	a.page(status, "delete-key", data{"Key": k, "Known": instanceNames(instances), "Users": fingerprint(k.Instances), "Error": message})
}

func (a *admin) deleteKey() {
	k, ok := a.namedKey()
	if !ok {
		return
	}
	refuse := func(message string) { a.confirmDeleteKey(http.StatusConflict, message) }
	if a.r.PostFormValue("users") != fingerprint(k.Instances) {
		refuse("The instances that use it have changed, look again.")
		return
	}
	// egress refuses if yet others use it by then.
	if !a.changeKey("delete "+k.Name, func(ctx context.Context) error { return a.keyStore.Remove(ctx, k.Name, k.Instances) }, refuse) {
		return
	}
	var err error
	for _, instance := range k.Instances {
		if err == nil {
			err = a.db.Record("key assign "+aikeys.None, instance)
		}
	}
	if err != nil {
		fail(a.w, err)
		return
	}
	a.to("/admin/keys", "keydeleted")
}
