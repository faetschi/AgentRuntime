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
{{define "delete-person"}}{{template "head" "Delete"}}{{template "admin" .}}
{{template "back" (to (printf "/admin/people/%s" .P.Name) .P.Display)}}
{{if or .Self .P.Admin}}{{if .Self}}{{template "err" "You can't delete yourself."}}{{else}}{{template "err" "A platform admin can't be deleted. First take the role away by command."}}{{end}}{{else}}
{{template "err" .Error}}
{{template "ask" (ask (printf "/admin/people/%s/delete" .P.Name) (printf "Delete %s?" .P.Display))}}
<ul>
{{template "warnings" .Warnings}}
{{template "ends" "The account and its roles are gone for good"}}
{{template "again" "Their running instances restart, running agents stop"}}
{{template "stays" "Instances, files, chats and the audit log stay"}}
</ul>
{{template "check" ((check "no-restart" "Don't restart").Why "What they left running then goes on.")}}
{{template "field" (field "confirm" (printf "Type “%s”" .P.Name) "")}}
{{template "buttons" ((buttons "trash-2" "Delete person" (printf "/admin/people/%s" .P.Name)).Danger)}}
</form>{{end}}{{end}}
`))
