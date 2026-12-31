package edge

import (
	"html/template"
	"net/http"
	"slices"
	"strings"
)

// Changing a person's display name and deleting a person.

func (a *admin) renamePerson() {
	p, ok := a.find()
	if !ok {
		return
	}
	if err := a.db.RenameUser(p.Name, a.r.PostFormValue("display")); err != nil {
		a.personError(http.StatusBadRequest, "rename", sentence(err))
		return
	}
	a.toPerson(p.Name, "saved")
}

func (a *admin) confirmDeletePerson(status int, message string) {
	p, ok := a.find()
	if !ok {
		return
	}
	all, err := a.store.Memberships()
	if err != nil {
		fail(a.w, err)
		return
	}
	// lockouts skips a disabled person, but deleting one also takes their memberships.
	all = slices.Clone(all)
	for n := range all {
		if all[n].User == p.Name {
			all[n].Disabled = false
		}
	}
	warnings := lockouts(all, p.Name, "")
	if p.Company {
		warnings = append(warnings, "If they may still log in at the company provider, they come back as a new account at their next login. To keep them out, disable them instead.")
	}
	a.page(status, "delete-person", data{"P": p, "Self": p.Name == a.me.Name, "Warnings": warnings, "Error": message})
}

func (a *admin) deletePerson() {
	p, ok := a.find()
	if !ok {
		return
	}
	if p.Name == a.me.Name {
		a.personError(http.StatusBadRequest, "delete", "You can't delete yourself.")
		return
	}
	if strings.TrimSpace(a.r.PostFormValue("confirm")) != p.Name {
		a.confirmDeletePerson(http.StatusBadRequest, "Type "+p.Name+" to confirm.")
		return
	}
	// As in startJob. The restarts are already recorded: if edge stops here, the next one runs them.
	a.jobs.mu.Lock()
	restarts, err := a.db.DeleteUser(p.Name, a.r.PostFormValue("no-restart") == "")
	for _, job := range restarts {
		a.launch(job, false)
	}
	a.jobs.mu.Unlock()
	if err != nil {
		a.personError(http.StatusBadRequest, "delete", sentence(err))
		return
	}
	what := "deleted"
	if len(restarts) > 0 {
		what = "deleted-restarts"
	}
	a.to("/admin/people", what)
}

var _ = template.Must(pages.Parse(`
{{define "rename-person"}}{{template "sheet" (sheet "rename" "Display name")}}<p>What people see. The user name stays.{{if .P.Company}} A later company login replaces it with the name from the company account.{{end}}</p>{{template "sheetBody"}}{{template "err" (index .Err "rename")}}
<form method="post" action="/admin/people/{{.P.Name}}/rename" class="row">
<label>Display name <input name="display" value="{{if .F.Has "display"}}{{.F.Get "display"}}{{else}}{{.P.Display}}{{end}}" required maxlength="80" autocomplete="off"></label>
<button class="quiet">Rename</button>
</form>{{template "sheetEnd"}}{{end}}

{{define "delete-sheet"}}{{template "sheet" ((sheet "delete" "Delete").Danger true)}}{{template "sheetBody"}}{{template "err" (index .Err "delete")}}
{{if .Self}}<p>This is you. You can't delete yourself.</p>
{{else if .P.Admin}}<p>A platform admin can't be deleted. First take the role away by command: <code>agentruntime user admin {{.P.Name}} off</code></p>
{{else}}<p>Removes the account. Instances and files stay.</p>
<p><a class="button danger" href="/admin/people/{{.P.Name}}/delete">Delete {{.P.Display}}…</a></p>{{end}}{{template "sheetEnd"}}{{end}}

{{define "delete-person"}}{{template "head" "Delete"}}{{template "admin" .}}
{{template "heading" (((heading (printf "Delete %s?" .P.Name) "").Under "/admin/people" "People").Under (printf "/admin/people/%s" .P.Name) .P.Display)}}
{{if or .Self .P.Admin}}{{if .Self}}{{template "err" "You can't delete yourself."}}{{else}}{{template "err" "A platform admin can't be deleted. First take the role away by command."}}{{end}}
<p><a href="/admin/people/{{.P.Name}}">Back</a></p>{{else}}
<form method="post" action="/admin/people/{{.P.Name}}/delete" class="plate narrow">
{{template "alert" .Error}}
{{template "warnings" .Warnings}}
<dl class="after">
<div><dt>Ends</dt><dd>{{.P.Display}} is logged out at once. The account, its login and its memberships are removed. This can't be undone.</dd></div>
<div><dt>Restarts</dt><dd>Their running instances restart, so nothing they left running goes on. Others there are back after a moment, but running agent tasks are interrupted.</dd></div>
<div><dt>Stays</dt><dd>All instances, files and chats, also an instance only they could open: give it to someone or delete it. The audit log.</dd></div>
</dl>
{{template "check" (check "no-restart" "Don't restart. What they left running then goes on.")}}
<label>Type “{{.P.Name}}” to confirm <input name="confirm" required autocapitalize="none" autocomplete="off"></label>
{{template "buttons" ((buttons "Delete" (printf "/admin/people/%s" .P.Name)).Danger)}}
</form>{{end}}{{end}}
`))
