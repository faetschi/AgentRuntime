package edge

import (
	"html/template"
	"net/http"
)

// Limiting the rights of an instance's users.

func (a *admin) limitedUsers() {
	id, ok := a.has()
	if !ok {
		return
	}
	on := a.r.PostFormValue("on")
	if on != "on" && on != "off" {
		a.instanceError(http.StatusBadRequest, "limited", "Choose on or off.")
		return
	}
	if err := a.db.SetLimitedUsers(id, on == "on"); err != nil {
		a.instanceError(http.StatusBadRequest, "limited", sentence(err))
		return
	}
	a.to("/admin/instances/"+id, "saved")
}

var _ = template.Must(pages.Parse(`
{{define "limited-users"}}{{template "sheet" (sheet "limited" "Limited rights for users")}}<p>Protects the settings everyone shares from accidents.</p>{{template "sheetBody"}}{{template "err" (index .Err "limited")}}
<p>{{if .I.LimitedUsers}}It is on: each User works in a project of their own. Only an Admin can change the settings, tools and instructions that apply to everyone, or rename and delete other people's chats.{{else}}It is off: every User can change the settings, tools and instructions that apply to everyone, and rename and delete other people's chats. Turned on, each User works in a project of their own. Nobody loses chats or files, and you can turn it off again.{{end}}</p>
<p class="hint">It is no protection against someone who means harm: all members still share the files and the terminal. Give people who must not see each other's work separate instances.</p>
<form method="post" action="/admin/instances/{{.I.ID}}/limited-users"><input type="hidden" name="on" value="{{if .I.LimitedUsers}}off{{else}}on{{end}}"><button class="quiet">Turn limited rights {{if .I.LimitedUsers}}off{{else}}on{{end}}</button></form>{{template "sheetEnd"}}{{end}}
`))
