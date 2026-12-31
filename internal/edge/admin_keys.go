package edge

import (
	"context"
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
{{define "key"}}{{template "head" .Title}}{{template "admin" .}}
{{template "heading" ((heading .Title "The key is stored on the server and never shown again, to nobody.").Under "/admin/keys" "AI keys")}}
<form method="post" action="{{.Action}}" class="narrow" autocomplete="off">
{{template "alert" .Error}}
{{if .Key}}<p>The new key works at once in every instance that uses {{.Key}}. The old one is gone.</p>{{else}}
<label>Name <input name="name" value="{{.F.Get "name"}}" required maxlength="40" autocapitalize="none" autocomplete="off" aria-describedby="name-help"></label>
<p class="hint" id="name-help">Up to 40 of a-z, 0-9 and -. Name it after the team or person, never after the key itself.</p>{{end}}
<label>Provider <select name="provider">{{range .Providers}}<option{{if eq . $.Provider}} selected{{end}}>{{.}}</option>{{end}}</select></label>
<label>Only for gateway: what it may use <input name="use" value="{{.Use}}" autocapitalize="none" autocomplete="off" aria-describedby="use-help"></label>
<p class="hint" id="use-help">anthropic, openai, google or &lt;gateway provider&gt;/&lt;model&gt;, with spaces between them.</p>
<label>API key, or the gateway's virtual key <input type="password" name="secret" required autocomplete="off"></label>
{{if .Me.Company}}<p>This works for 10 minutes after you logged in. Later, log out and in again first.</p>{{else}}
<label>Your own password <input type="password" name="password" required autocomplete="current-password"></label>{{end}}
{{template "buttons" (buttons "Save key" "/admin/keys")}}
</form>{{end}}

{{define "delete-key"}}{{template "head" "Delete a key"}}{{template "admin" .}}
{{template "heading" ((heading (printf "Delete the key “%s”?" .Key.Name) "").Under "/admin/keys" "AI keys")}}
<form method="post" action="/admin/keys/{{.Key.Name}}/delete" class="plate narrow">
{{template "alert" .Error}}
<dl class="after">
<div><dt>Ends</dt><dd>The key is deleted here. It stays valid at the provider until you revoke it there.</dd></div>
{{if .Key.Instances}}<div><dt>In use by</dt><dd>{{range .Key.Instances}}<a href="/admin/instances/{{.}}">{{with index $.Known .}}{{.}}{{else}}{{.}} (no such instance){{end}}</a> <input type="hidden" name="instance" value="{{.}}">{{end}}</dd></div>
<div><dt>They get</dt><dd>No company key (none). Their AI stops at once, until you assign another key or their members add a plan of their own. They don't get the default key by themselves, as that could cost money.</dd></div>{{end}}
</dl>
{{template "buttons" ((buttons "Delete key" "/admin/keys").Danger)}}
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
	a.keyForm(status, message, aikeys.Entry{}, data{"Title": "Create an AI key", "Action": "/admin/new-key"})
}

func (a *admin) replaceKey(status int, message string) {
	if k, ok := a.namedKey(); ok {
		a.keyForm(status, message, k, data{"Title": "Replace the key " + k.Name, "Action": "/admin/keys/" + k.Name + "/replace"})
	}
}

func (a *admin) keyForm(status int, message string, k aikeys.Entry, d data) {
	d["Error"], d["Key"], d["Provider"], d["Use"] = message, k.Name, k.Provider, strings.Join(k.Use, " ")
	if a.r.PostForm.Has("provider") {
		d["Provider"], d["Use"] = a.r.PostForm.Get("provider"), a.r.PostForm.Get("use")
	}
	d["Providers"] = aikeys.Providers
	a.page(status, "key", d)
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
	// Not ended with the request: a key that is stored must get into the audit log.
	if err := a.keyStore.Save(context.WithoutCancel(a.r.Context()), name, k, replace); err != nil {
		refuse(http.StatusBadRequest, sentence(err))
		return
	}
	action, what := "key create ", "created"
	if replace {
		action, what = "key replace ", "replaced"
	}
	if err := a.db.Record(action+name, ""); err != nil {
		fail(a.w, err)
		return
	}
	a.to("/admin/keys", what)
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
	a.page(status, "delete-key", data{"Key": k, "Known": instanceNames(instances), "Error": message})
}

func (a *admin) deleteKey() {
	k, ok := a.namedKey()
	if !ok {
		return
	}
	_ = a.r.ParseForm()               // without a readable form nothing is confirmed
	shown := a.r.PostForm["instance"] // the instances the admin saw; egress refuses if others use the key by now
	if err := a.keyStore.Remove(context.WithoutCancel(a.r.Context()), k.Name, shown); err != nil {
		a.confirmDeleteKey(http.StatusConflict, sentence(err))
		return
	}
	err := a.db.Record("key delete "+k.Name, "")
	for _, instance := range shown {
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
