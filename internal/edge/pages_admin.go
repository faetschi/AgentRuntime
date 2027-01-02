package edge

import "html/template"

var _ = template.Must(pages.Parse(`
{{define "places"}}<datalist id="places">{{range .Instances}}<option value="{{.ID}}">{{.Name}}</option>{{end}}</datalist>{{end}}

{{define "overview"}}{{template "head" "Overview"}}{{template "admin" .}}
{{template "heading" (heading "Overview")}}
<div class="tiles">
<a class="plate tile" href="/admin/instances"><span>Running</span><strong>{{if .Unknown}}not known{{else}}{{len .Running}}{{end}}{{with .Places}} <small>of {{.}} places</small>{{end}}</strong>{{if .Places}}<span class="sockets" aria-hidden="true">{{range .Running}}<i class="lit"></i>{{end}}{{range .Free}}<i></i>{{end}}</span>{{end}}</a>
<a class="plate tile" href="/admin/people"><span>People</span><strong>{{.People}}</strong>{{with .Disabled}}<small>{{.}} disabled</small>{{end}}</a>
<a class="plate tile" href="/admin/keys"><span>AI keys</span><strong>{{if .KeysDown}}not known{{else}}{{.KeyCount}}{{end}}</strong></a>
<div class="plate tile"><span>Server disk{{with .Disk}} <span class="whole">{{.Free}} free</span>{{end}}</span>{{with .Disk}}<strong>{{.Used}}</strong><small>of {{.Total}} used</small>{{template "bar" .Bar}}{{else}}<strong>not known</strong>{{end}}</div>
</div>
<div class="cols"><div class="stack">
<section class="plate">{{if .Problems}}<h2>Needs attention <span class="count">{{.Problems}}</span></h2>{{else if .NotAllKnown}}<h2>{{template "lamp" (lamp "unknown" "Not everything is known right now")}}</h2>{{else}}<h2>{{template "lamp" (lamp "running" "Everything is all right")}}</h2>{{end}}
{{with .Notices}}<ul class="rows">{{range .}}
<li class="{{.Level}}">{{if eq .Level "hint"}}{{icon "user-plus"}}{{else if eq .Level "warn"}}{{icon "triangle-alert"}}{{else if eq .Level "unsure"}}{{icon "circle-help"}}{{else}}{{icon "circle-alert"}}{{end}}<div><strong>{{.Title}}</strong>
{{with .Links}}<p class="links">{{range .}}{{template "piece" .}} {{end}}</p>{{end}}
{{with .More}}<details class="more"><summary>{{len .}} more</summary><p class="links">{{range .}}{{template "piece" .}} {{end}}</p></details>{{end}}
<details class="more advice"><summary>What to do</summary><p>{{.Text}}{{with .Run}} <code>{{.}}</code>{{end}}{{with .Guide}} <a href="{{.}}" rel="noreferrer">The guide says how</a>{{end}}</p></details></div></li>{{end}}
</ul>{{end}}{{template "panelEnd"}}

{{if or .Instances .Running}}{{template "panel" (panel "health" "Health")}}
{{if .Unknown}}<p class="hint">Which instances run is not known right now.</p>{{else if .NoHealth}}<p class="hint">Whether they answer is not known right now.</p>{{end}}
<ul class="healths">{{range .Busy}}<li><a href="{{.Href}}">{{.Name}}</a>{{template "lamp" .Lamp}}</li>{{end}}{{range .Running}}
<li>{{if .Href}}<a href="{{.Href}}">{{.Name}}</a>{{else}}<strong>{{.Name}}</strong>{{end}}{{template "lamp" .Lamp}}</li>{{end}}</ul>
<p class="hint apart"><a href="/admin/instances">All {{.Instances}}</a>{{if not .Unknown}}{{with .Stopped}} <span>{{.}} stopped</span>{{end}}{{end}}</p>
{{template "panelEnd"}}{{end}}
{{if not .Instances}}{{template "panel" (panel "start" "Start here")}}
<ol class="steps">
<li><strong><a href="/admin/new-person">Create the first people</a></strong> With company login they appear here after their first login.</li>
<li><strong><a href="/admin/new-instance">Create an instance</a></strong> One per team, or one per person.</li>
<li><strong>Add members to it</strong> On the instance's page. Then they can open it.</li>
<li><strong><a href="/admin/keys">Check the AI key</a></strong> Without one, the AI in the instance does not answer.</li>
</ol>
{{template "panelEnd"}}{{end}}
</div>
{{template "panel" (panel "latest" "Latest")}}
<ul class="rows">{{range .Log}}
<li><div>{{template "piece" .Who}} {{template "what" .What}}<small>{{template "time" (ago .At)}}</small></div></li>{{else}}
<li>Nothing yet.</li>{{end}}
</ul>
<p class="hint"><a href="/admin/audit">Audit log</a></p>
{{template "panelEnd"}}
</div>{{end}}

{{define "help"}}{{template "head" "Help"}}{{template "admin" .}}
{{template "heading" (heading "Help")}}
<dl class="plate words">
<div><dt>Instance</dt><dd>A workspace for a team or one person, where people and AI agents work together. Its members share everything in it. Other instances can't see it.</dd></div>
<div><dt>Running and stopped</dt><dd>A running instance uses memory on the server. It stops by itself after {{.Idle}} without use, and starts when a member opens it, which takes a moment. Files and chats stay.</dd></div>
<div><dt>Keep running</dt><dd>The instance also runs when nobody uses it, and starts again after a crash. Only while the server's disk is low and the instance is over its disk limit does it stop. Turn it on only if something in it must work around the clock: it always takes a place.</dd></div>
<div><dt>Health</dt><dd><strong>Not answering:</strong> it runs, but was asked more than once and did not answer. Stop it, then open it again. <strong>Nearly full:</strong> 90% of its memory or disk is taken. <strong>Answers slowly:</strong> an answer took a second or more. <strong>Just started:</strong> nobody could ask it yet. <strong>Running, health not known:</strong> it runs, but nobody could ask it for a while, so it may be fine or not. If that goes on for some minutes, stop it, then open it again. <strong>Stopped</strong> is normal: nobody uses it. <strong>Memory ran out:</strong> its programs needed more than it may use, or the whole server had no memory left, and that ended it. Opening it starts it again.</dd></div>
<div><dt>AI key</dt><dd>What pays for the AI. <strong>default</strong> is the company's shared key. A <strong>named key</strong> is for some teams or people. <strong>none</strong> means no company key: the instance uses a plan of its own, which someone in it adds in Pi Roam, under Models → Add provider.</dd></div>
<div><dt>User, Admin, platform admin</dt><dd>A User works in the instance and can also change its settings, such as an own AI plan, unless the rights of Users are limited. An Admin always can, and can also give roles and invite in Pi Roam. A platform admin sees these admin pages.</dd></div>
<div><dt>Disable and delete</dt><dd>A disabled person can't log in, and can be enabled again. A deleted instance is gone from here, but its files and backups stay on the server.</dd></div>
</dl>{{end}}

{{define "people"}}{{template "head" "People"}}{{template "admin" .}}
<div class="head"><h1>People</h1><form method="get" action="/admin/people" role="search" class="tools">{{template "finder" ((finder "q" "Search people" "").Is .Q)}}<button class="quiet nojs">Search</button>{{if .Q}} <a href="/admin/people">Show everyone</a>{{end}}</form>
<div class="do"><a class="button" href="/admin/new-person">{{icon "user-plus"}}New person</a></div></div>
{{template "done" .Done}}
{{if .Rows}}<div class="plate table"><table class="people">
<thead><tr><th scope="col">Name</th><th scope="col">Access</th><th scope="col">Login</th><th scope="col">Instances</th><th scope="col"><span class="hidden">More</span></th></tr></thead>
<tbody>{{range .Rows}}<tr>
<td data-label="Name" class="name"><a href="/admin/people/{{.Name}}">{{.Display}}</a>{{if .Admin}} <span class="tag">{{icon "shield"}}Platform admin</span>{{end}}<small>{{.Name}}</small></td>
<td data-label="Access">{{if .Disabled}}{{template "lamp" (lamp "disabled" "Disabled")}}{{else if .Off}}{{template "lamp" (lamp "warn" "Can't log in")}}<small>{{.Off}}</small>{{else}}{{template "lamp" (lamp "enabled" "Enabled")}}{{end}}</td>
<td data-label="Login"><span class="tag">{{if .Company}}{{icon "building-2"}}Company{{else}}{{icon "lock"}}Password{{end}}</span></td>
<td data-label="Instances"><div class="chips">{{range .In}}<a class="chip" href="/admin/instances/{{.Instance}}" title="{{if .Admin}}Admin{{else}}User{{end}}">{{if .Admin}}{{icon "shield"}}<span class="hidden">Admin of </span>{{else}}{{icon "user"}}{{end}}{{index $.Names .Instance}}</a>{{else}}<span class="none">None yet</span>{{end}}</div></td>
<td class="act">{{template "menu" .Menu}}</td>
</tr>{{end}}</tbody></table></div>
<p class="key-to">{{icon "shield"}}Admin {{icon "user"}}User</p>
{{else}}{{template "empty" (empty "search" "Nobody found" "")}}{{end}}{{end}}

{{define "new-person"}}{{template "head" "New person"}}{{template "admin" .}}
{{template "heading" ((heading "New person").Under "/admin/people" "People")}}
{{if .LocalOff}}{{template "err" "Password login is turned off, so someone created here can't log in."}}{{end}}{{template "err" .Error}}
<form method="post" action="/admin/people" class="plate form" data-checked>
{{template "field" (((((field "display" "Name" "What others see. At most 80 characters").Is (.F.Get "display")).Wrong (index .Wrong "display").Message).Checked "display").NotNeeded)}}
{{template "field" ((((field "name" "User name" "For the login. Letters without accents, digits and . _ @ + -. Can't be changed later").Is (.F.Get "name")).Wrong (index .Wrong "user").Message).Checked "user")}}
{{template "field" ((((field "password" "Password" (printf "At least %d characters" .Min)).Secret "new-password").Between .Min .Max).Wrong (index .Wrong "password").Message)}}
{{template "field" ((((field "again" "Password again" "The same again").Secret "new-password").SameAs "password").Wrong (index .Wrong "again").Message)}}
{{template "buttons" (buttons "user-plus" "Create person" "/admin/people")}}
</form>
<p class="hint">People with a company account don't need this: they appear after their first login.</p>{{end}}

{{define "person"}}{{template "head" .P.Display}}{{template "admin" .}}
<div class="head"><div>{{template "back" (to "/admin/people" "People")}}{{template "rename" (rename (printf "/admin/people/%s/rename" .P.Name) "display" "Name of the person" .P.Display (.F.Get "display"))}}
<div class="sub">{{if .P.Disabled}}{{template "lamp" (lamp "disabled" "Disabled")}}{{else if .LoginOff}}{{template "lamp" (lamp "warn" "Can't log in")}}<span>{{.LoginOff}}</span>{{else}}{{template "lamp" (lamp "enabled" "Enabled")}}{{end}}<span>{{.P.Name}}</span><span class="tag">{{if .P.Company}}{{icon "building-2"}}Company{{else}}{{icon "lock"}}Password{{end}}</span>{{if .P.Company}}{{template "info" (info "the name" "Another name in the company account replaces this one at the next login.")}}{{end}}</div></div>
<div class="do">{{if .P.Disabled}}{{if not .P.Admin}}<form method="post" action="/admin/people/{{.P.Name}}/enable"><button>{{icon "user-check"}}Enable</button></form>{{end}}{{else if not .Self}}<a class="button stop" href="/admin/people/{{.P.Name}}/disable" data-ask>{{icon "user-x"}}Disable</a>{{end}}{{template "menu" ((menu .P.Display).Item "scroll-text" (printf "/admin/audit?person=%s" (urlquery .P.Name)) "Audit log")}}</div></div>
{{template "done" .Done}}{{template "errs" .Err}}
<div class="cols"><div class="stack">
{{template "panel" (((panel "add" "Instances").Of (len .P.In)).Help "roles" "A User works in the instance and can change its settings, unless the rights of Users are limited. An Admin always can, and can also give roles.")}}
{{if .P.In}}<table class="members">
<thead><tr><th scope="col">Name</th><th scope="col">Role</th><th scope="col"><span class="hidden">Remove</span></th></tr></thead>
<tbody>{{range .P.In}}<tr>
<td data-label="Name" class="name"><a href="/admin/instances/{{.Instance}}">{{index $.Names .Instance}}</a><small>{{.Instance}}</small></td>
<td data-label="Role"><form method="post" action="/admin/instances/{{.Instance}}/members" class="auto" autocomplete="off" data-auto><input type="hidden" name="user" value="{{.User}}">{{template "role" (role (printf "Role in %s" (index $.Names .Instance)) .Admin)}}<button class="quiet nojs">Save</button>{{template "sign"}}</form></td>
<td class="act"><a class="button icon" href="/admin/instances/{{.Instance}}/members/{{.User}}/remove?from=person" title="Remove" aria-label="Remove from {{index $.Names .Instance}}" data-ask>{{icon "user-minus"}}</a></td>
</tr>{{end}}</tbody></table>{{else}}{{template "empty" (empty "box" "In no instance yet" "There is nothing they can open.")}}{{end}}
{{if .Others}}<form method="post" action="/admin/people/{{.P.Name}}/instances" class="add" autocomplete="off">{{template "finder" ((finder "instance" "Add to an instance" "places").Needed)}}{{template "role" (role "Role there" false)}}<button>{{icon "plus"}}Add</button></form>{{end}}
{{template "panelEnd"}}</div>
<div class="stack side">
{{if and (not .P.Company) (not .P.Admin)}}{{template "panel" ((panel "password" "New password").Help "a new password" "They are logged out at once and need the new password to come back.")}}
<form method="post" action="/admin/people/{{.P.Name}}/password" class="form" data-checked>
{{template "field" (((field "password" "New password" (printf "At least %d characters" .Min)).Secret "new-password").Between .Min .Max)}}
{{template "field" (((field "again" "New password again" "The same again").Secret "new-password").SameAs "password")}}
<p class="buttons"><button class="quiet">Set password</button></p></form>{{template "panelEnd"}}{{end}}
<section class="plate one"><h2>Platform admin <span class="count">{{if .P.Admin}}Yes{{else}}No{{end}}</span>{{template "info" (info "platform admins" "Sees these admin pages and can change everything here.")}}</h2>
<details class="more"><summary>Change</summary><p>By command on the server only, so that a stolen browser session can't make or take over an admin:</p>
<p><code>docker exec -it agentruntime-edge agentruntime user admin {{.P.Name}} {{if .P.Admin}}off{{else}}on{{end}}</code></p>{{if .P.Admin}}{{if not .P.Company}}<p><code>docker exec -it agentruntime-edge agentruntime user passwd {{.P.Name}}</code></p>{{end}}{{if .P.Disabled}}<p><code>docker exec -it agentruntime-edge agentruntime user enable {{.P.Name}}</code></p>{{end}}{{end}}</details>{{template "panelEnd"}}
</div></div>
<p class="end">{{if .Self}}<small>This is you. You can't disable or delete yourself.</small>{{else if .P.Admin}}<small>A platform admin can't be deleted. First take the role away.</small>{{else}}<a class="button grave" href="/admin/people/{{.P.Name}}/delete" data-ask>{{icon "trash-2"}}Delete person</a>{{end}}</p>
<datalist id="places">{{range .Others}}<option value="{{.ID}}">{{.Name}}</option>{{end}}</datalist>{{end}}

{{define "disable"}}{{template "head" "Disable"}}{{template "admin" .}}
{{template "back" (to (printf "/admin/people/%s" .P.Name) .P.Display)}}
{{if .Self}}{{template "err" "You can't disable yourself."}}{{else}}
{{template "ask" (ask (printf "/admin/people/%s/disable" .P.Name) (printf "Disable %s?" .P.Display))}}
<ul>
{{template "warnings" .Warnings}}
{{template "ends" "Logged out at once, can't log in"}}
{{template "again" "Their running instances restart, running agents stop"}}
{{if .P.Admin}}{{template "stays" "Files, chats and roles stay. Enabling again is by command"}}{{else}}{{template "stays" "Files, chats and roles stay. You can enable them again"}}{{end}}
</ul>
{{template "check" ((check "no-restart" "Don't restart").Why "What they left running then goes on.")}}
{{template "buttons" ((buttons "user-x" "Disable" (printf "/admin/people/%s" .P.Name)).Stop)}}
</form>{{end}}{{end}}

{{define "remove"}}{{template "head" "Remove"}}{{template "admin" .}}
{{$back := printf "/admin/instances/%s" .ID}}{{if eq .From "person"}}{{$back = printf "/admin/people/%s" .User}}{{end}}
{{template "back" (to $back "Back")}}
{{template "ask" (ask (printf "/admin/instances/%s/members/%s/remove" .ID .User) (printf "Remove %s from %s?" .Who .Name))}}
<input type="hidden" name="from" value="{{.From}}">
<ul>
{{template "warnings" .Warnings}}
{{template "ends" "They can't open it any more"}}
{{template "again" "If it runs, it restarts: running agents stop"}}
{{template "stays" "All files and chats stay, also theirs"}}
</ul>
{{template "check" ((check "no-restart" "Don't restart").Why "For someone who just changes teams. What they left running then goes on.")}}
{{template "buttons" ((buttons "user-minus" "Remove" $back).Danger)}}
</form>{{end}}

{{define "demote"}}{{template "head" "Change role"}}{{template "admin" .}}
{{template "back" (to (printf "/admin/instances/%s" .ID) "Back")}}
{{template "ask" (ask (printf "/admin/instances/%s/members" .ID) (printf "Make %s a User?" .User))}}
<ul>
{{template "warnings" .Warnings}}
{{template "ends" "Nobody in it can give roles or invite in Pi Roam. With limited rights, nobody can change its shared settings either"}}
{{template "stays" "The members can go on working"}}
</ul>
<input type="hidden" name="user" value="{{.User}}"><input type="hidden" name="role" value="member"><input type="hidden" name="confirm" value="yes">
{{template "buttons" ((buttons "user" "Make User" (printf "/admin/instances/%s" .ID)).Danger)}}
</form>{{end}}

{{define "interrupt"}}{{template "head" .Label}}{{template "admin" .}}
{{template "back" (to (printf "/admin/instances/%s" .ID) .Name)}}
{{template "ask" (ask (printf "/admin/instances/%s/%s" .ID .Action) (printf "%s %s?" .Label .Name))}}
<ul>
{{template "ends" "Running programs and agents stop"}}
{{if eq .Action "backup"}}{{template "again" "If it runs, it starts again after the backup"}}{{template "stays" "The backup stays on this server until you copy it away"}}
{{else}}{{if .KeepRunning}}{{template "again" "It starts again by itself, because keep running is on"}}{{else}}{{template "again" "It starts again when a member opens it"}}{{end}}{{template "stays" "Files and chats stay"}}{{end}}
</ul>
{{if eq .Action "backup"}}{{template "buttons" (buttons "hard-drive-download" "Back up" (printf "/admin/instances/%s" .ID))}}{{else}}{{template "buttons" ((buttons "square" "Stop" (printf "/admin/instances/%s" .ID)).Stop)}}{{end}}
</form>{{end}}

{{define "instances"}}{{template "head" "Instances"}}{{template "admin" .}}
<div class="head"><h1>Instances</h1>{{if .Count}}<form method="get" action="/admin/instances" role="search" class="tools">{{template "finder" ((finder "q" "Search instances" "").Is .Q)}}<button class="quiet nojs">Search</button>{{if .Q}} <a href="/admin/instances">Show all</a>{{end}}</form>{{end}}
<div class="do"><a class="button" href="/admin/new-instance">{{icon "plus"}}New instance</a></div></div>
{{if .Count}}{{if .Rows}}<div class="plate table"><table class="list">
<thead><tr><th scope="col">Name</th><th scope="col">Health</th><th scope="col">Members</th><th scope="col">AI key</th><th scope="col">Memory</th><th scope="col">Disk</th><th scope="col"><span class="hidden">More</span></th></tr></thead>
<tbody>{{range .Rows}}<tr>
<td data-label="Instance" class="name"><a href="/admin/instances/{{.ID}}">{{.Name}}</a>{{if .KeepRunning}} <span class="tag">{{icon "infinity"}}Keeps running</span>{{end}}<small>{{.ID}}</small></td>
<td data-label="Health">{{template "lamp" (lamp .Health.Kind .Health.Word)}}{{if .Health.Silent}}<small>{{with .Health.Answered}}last answer {{template "time" (ago .)}}{{else}}never answered{{end}}</small>{{else if not .Health.Running}}{{with .Health.RanOut}}<small>{{template "time" (ago .)}}</small>{{end}}{{end}}</td>
<td data-label="Members"><span class="tag">{{icon "users"}}{{len .Members}}<span class="hidden"> members</span></span></td>
<td data-label="AI key"><span class="tag">{{icon "key-round"}}{{.Key}}</span></td>
<td data-label="Memory">{{with .Health.Memory}}<div class="small-meter"><span>{{.Text}}</span>{{template "bar" .}}</div>{{else}}{{if .Health.Running}}<small>not known</small>{{end}}{{end}}</td>
<td data-label="Disk"><div class="small-meter"><span>{{.Disk.Home.Text}}{{with .Disk.Limit}} <span class="whole">of {{.}}</span>{{end}}</span>{{if .Disk.Limit}}{{template "bar" .Disk.Home}}{{end}}{{with .Disk.Tmp.Text}}<small>+ {{.}} temporary</small>{{end}}{{if eq .Disk.Enforced "not enforced"}}<small>not enforced</small>{{end}}</div></td>
<td class="act">{{template "menu" .Menu}}</td>
</tr>{{end}}</tbody></table></div>
<p class="hint">{{.Measured}}</p>{{else}}{{template "empty" (empty "search" "No instance found" "")}}{{end}}
{{else}}{{template "empty" (empty "box" "No instances yet" "Create one for your first team, then add its members.")}}{{end}}{{end}}

{{define "new-instance"}}{{template "head" "New instance"}}{{template "admin" .}}
{{template "heading" ((heading "New instance").Under "/admin/instances" "Instances")}}
{{template "err" .Error}}
<form method="post" action="/admin/instances" class="plate form" autocomplete="off" data-checked>
{{template "field" ((((((field "name" "Name" "What people see. At most 80 characters").Is (.F.Get "name")).Wrong (index .Wrong "name").Message).Checked "name").For "id").NotNeeded)}}
{{template "field" (((((field "id" "ID" "Becomes the address and can't be changed later. a-z, 0-9 and -, at most 30").Is (.F.Get "id")).Wrong (index .Wrong "id").Message).Checked "id").End (printf ".%s" .Host))}}
{{with (index .Wrong "id").Suggest}}<p class="hint nojs">{{.}} is free.</p>{{end}}
<div class="old"{{if not (index .Wrong "id").Old}} hidden{{end}}>{{template "check" (((check "reuse" "Use the old data").Why "The new members can read what the deleted instance left. If it was deleted by command, also check which AI key it has.").On (ne (.F.Get "reuse") ""))}}</div>
{{template "buttons" (buttons "plus" "Create instance" "/admin/instances")}}
</form>{{end}}

{{define "instance"}}{{template "head" .I.Name}}{{template "admin" .}}
<div class="head"><div>{{template "back" (to "/admin/instances" "Instances")}}{{template "rename" (rename (printf "/admin/instances/%s/rename" .I.ID) "name" "Name of the instance" .I.Name (.F.Get "name"))}}
<div class="sub">{{template "lamp" (lamp .I.Health.Kind .I.Health.Word)}}<span>{{.I.ID}}.{{.Host}}</span></div></div>
<div class="do">{{if .Busy}}<a class="button quiet nojs" href="">{{icon "refresh-cw"}}Check again</a><button disabled>{{icon "hard-drive-download"}}Back up</button>{{if ne .I.State "stopped"}}<button disabled>{{icon "square"}}Stop</button>{{end}}{{else}}<a class="button quiet" href="/admin/instances/{{.I.ID}}/backup" data-ask>{{icon "hard-drive-download"}}Back up</a>{{if ne .I.State "stopped"}}<a class="button stop" href="/admin/instances/{{.I.ID}}/stop" data-ask>{{icon "square"}}Stop</a>{{end}}{{end}}
{{template "menu" (((menu .I.Name).Item "history" "#restore" "Restore a backup").Item "scroll-text" (printf "/admin/audit?instance=%s" .I.ID) "Audit log")}}
<div class="switches">{{if or .I.LimitedUsers (gt (len .I.Members) 1)}}{{template "switch" ((switch (printf "/admin/instances/%s/limited-users" .I.ID) "Limited rights for users" .I.LimitedUsers).Help "Each User works in a project of their own and can't change what applies to everyone. This is against accidents and no wall: all still share the files and the terminal.")}}{{end}}
{{template "switch" ((switch (printf "/admin/instances/%s/keep-running" .I.ID) "Keep running" .I.KeepRunning).Help (printf "On: it also runs when nobody uses it, starts again after a crash, and always takes one of the places for running instances. Off: it stops after %s without use." .Idle))}}</div></div></div>
{{template "done" .Done}}{{template "errs" .Err}}{{template "failed" .Failed}}
<div class="cols">{{if .I.Health.Wrong}}{{template "instance-how" .}}{{template "instance-who" .}}{{else}}{{template "instance-who" .}}{{template "instance-how" .}}{{end}}</div>
<details class="more"><summary>Restore a backup</summary><p id="restore">On the server, with the backup's file name. It replaces what is in the instance now.</p><p><code>docker exec -it agentruntime-edge agentruntime instance restore {{.I.ID}} &lt;file&gt;</code></p></details>
<p class="end"><a class="button grave" href="/admin/instances/{{.I.ID}}/delete" data-ask>{{icon "trash-2"}}Delete instance</a> <small>Files and backups stay on the server.</small></p>{{end}}

{{define "instance-who"}}<div class="stack" id="who">
{{template "panel" (((panel "member" "Members").Of (len .I.Members)).Help "members" "Members share all files, chats and agents in it, and can change its settings, unless the rights of Users are limited. An Admin always can, and can also give roles.")}}
{{if .I.Members}}<table class="members">
<thead><tr><th scope="col">Name</th><th scope="col">Role</th><th scope="col"><span class="hidden">Remove</span></th></tr></thead>
<tbody>{{range .I.Members}}<tr>
<td data-label="Name" class="name"><a href="/admin/people/{{.User}}">{{index $.Names .User}}</a>{{if .Disabled}} <span class="tag">{{icon "user-x"}}Disabled</span>{{end}}<small>{{.User}}</small></td>
<td data-label="Role"><form method="post" action="/admin/instances/{{.Instance}}/members" class="auto" autocomplete="off" data-auto><input type="hidden" name="user" value="{{.User}}">{{template "role" (role (printf "Role of %s" (index $.Names .User)) .Admin)}}<button class="quiet nojs">Save</button>{{template "sign"}}</form></td>
<td class="act"><a class="button icon" href="/admin/instances/{{.Instance}}/members/{{.User}}/remove" title="Remove" aria-label="Remove {{index $.Names .User}}" data-ask>{{icon "user-minus"}}</a></td>
</tr>{{end}}</tbody></table>{{else}}{{template "empty" (empty "users" "No members yet" "Nobody can open it until you add someone.")}}{{end}}
{{if .Others}}<form method="post" action="/admin/instances/{{.I.ID}}/members" class="add" autocomplete="off">{{template "finder" ((finder "user" "Add a person" "everyone").Needed)}}{{template "role" (role "Role of the new member" false)}}<button>{{icon "user-plus"}}Add</button></form>
<datalist id="everyone">{{range .Others}}<option value="{{.Name}}">{{.Display}}{{if .Disabled}} (disabled){{end}}</option>{{end}}</datalist>{{else}}<p class="hint">Everyone is a member.</p>{{end}}
{{template "panelEnd"}}{{template "jobs" .}}
</div>{{end}}
{{define "instance-how"}}<div class="stack side" id="how">
{{template "panel" ((panel "disk" "Health").Help "disk and memory" (printf "%s %s To make room, its members delete files in it." .Measured .DiskHelp))}}
<div class="meters">{{with .I.Health.Memory}}{{template "meter" (meter "Memory" . $.I.Health.Limit)}}{{end}}
{{template "meter" (meter "Disk" .I.Disk.Home .I.Disk.Limit)}}{{if .I.Disk.Tmp.Text}}{{template "meter" (meter "Temporary files" .I.Disk.Tmp .I.Disk.Limit)}}{{end}}</div>
<dl class="facts">{{if .I.Health.Running}}{{if .I.Health.Measured}}<div><dt>Last answer</dt><dd>{{with .I.Health.Answered}}{{template "time" (ago .)}}{{else}}none yet{{end}}</dd></div>{{else}}<div><dt>Memory and answers</dt><dd>not known {{if .I.Health.JustStarted}}yet{{else}}now{{end}}</dd></div>{{end}}{{with .I.Health.Since}}<div><dt>Running for</dt><dd>{{template "time" (lasting .)}}</dd></div>{{end}}{{end}}
{{with .I.Health.RanOut}}<div class="warn"><dt>{{icon "triangle-alert"}}Memory ran out</dt><dd>{{template "time" (ago .)}}</dd></div>{{end}}{{if eq .I.Disk.Enforced "not enforced"}}<div><dt>Disk limit</dt><dd>not enforced</dd></div>{{end}}</dl>
{{template "panelEnd"}}
{{template "panel" ((panel "key" "AI key").Help "the AI key" "Pays for the AI in this instance. default is the company's shared key. With none, someone in it adds a plan of their own in Pi Roam, under Models → Add provider. After a change to another provider or to none, stop the instance and open it again.")}}
{{if .KeysDown}}<p class="hint">The AI keys can't be read right now.</p>{{else}}
<form method="post" action="/admin/instances/{{.I.ID}}/key" class="auto" autocomplete="off" data-auto="reload" data-page="/admin/instances/{{.I.ID}}">{{template "key" (keyChoice .Keys .I.Key)}}<button class="quiet nojs">Save</button>{{template "sign"}}</form>
{{with .KeyEntry}}<p class="hint">{{.Provider}}, <a href="/admin/keys/{{.Name}}">details</a></p>{{range budgets . $.Euros}}{{template "budget" .}}{{with .Rate}}<p class="hint">Converted from US dollars, {{.}}</p>{{end}}{{end}}{{else}}<p class="hint">{{.KeyNote}}</p>{{end}}{{end}}{{template "panelEnd"}}
</div>{{end}}

{{define "deleted"}}{{template "head" "Deleted"}}{{template "admin" .}}
{{template "heading" ((heading (printf "%s was deleted" .ID)).Under "/admin/instances" "Instances")}}
{{template "done" .Done}}{{template "failed" .Failed}}
<p>Its data and backups are still on the server.</p>
<details class="more"><summary>Find its data</summary><p>On the server, this shows the name of its Docker volume.</p><p><code>docker volume ls -q -f label=agentruntime.instance={{.ID}} -f name=ar-v-{{.ID}}</code></p></details>
{{if .Busy}}<p class="nojs"><a class="button quiet" href="">{{icon "refresh-cw"}}Check again</a></p>{{else}}<p>If its container is still there, <a href="/admin/instances/{{.ID}}/delete">delete it again</a>.</p>{{end}}
{{template "jobs" .}}{{end}}

{{define "delete"}}{{template "head" "Delete"}}{{template "admin" .}}
{{template "back" (to (printf "/admin/instances/%s" .ID) .Name)}}
{{template "err" .Error}}
{{template "ask" (ask (printf "/admin/instances/%s/delete" .ID) (printf "Delete %s?" .Name))}}
<ul>
{{template "ends" "Its members can't open it any more"}}
{{template "ends" "Running programs and agents stop"}}
{{template "stays" "Files and backups stay on the server. An instance with the same ID can use them again"}}
</ul>
{{template "field" (field "confirm" (printf "Type “%s”" .ID) "")}}
{{template "buttons" ((buttons "trash-2" "Delete instance" (printf "/admin/instances/%s" .ID)).Danger)}}
</form>{{end}}

{{define "keys"}}{{template "head" "AI keys"}}{{template "admin" .}}
{{template "heading" ((heading "AI keys").Action "plus" "/admin/new-key" "New key")}}
{{template "done" .Done}}{{template "err" .Error}}
{{if .KeysDown}}{{template "err" "The AI keys can't be read right now. To see why, run this on the server: docker logs agentruntime-egress"}}{{else}}
<div class="plate table"><table class="keys">
<thead><tr><th scope="col">Key</th><th scope="col">Used by</th><th scope="col">{{if .Gateway}}Spent{{end}}</th><th scope="col"><span class="hidden">More</span></th></tr></thead>
<tbody><tr>
<td data-label="Key" class="name"><strong>default</strong>{{with .Listing.DefaultProvider}}<small>{{.}}</small>{{else}}{{if .Default}} {{template "lamp" (lamp "failed" "Not set")}}{{else}}<small>not set</small>{{end}}{{end}}</td>
<td data-label="Used by">{{with .Default}}{{template "chips" .}}{{else}}<span class="none">Nobody</span>{{end}}</td><td data-label="Spent"></td>
<td class="act">{{template "info" (info "the default key" "The company's shared key, for every instance without another one. It is OPENCODE_API_KEY in the file .env on the server. What it spends is not known here. The numbers below are the AI gateway's estimates.")}}</td>
</tr>{{range .Rows}}<tr>
<td data-label="Key" class="name">{{if eq .Name "none"}}<strong>none</strong><small>own plan</small>{{else}}<a href="/admin/keys/{{.Name}}">{{.Name}}</a><small>{{.Provider}}</small>{{end}}</td>
<td data-label="Used by">{{with .Chips}}{{template "chips" .}}{{end}}{{range .Lost}}<form method="post" action="/admin/keys" class="auto"><span>{{.}} (no such instance)</span><input type="hidden" name="instance" value="{{.}}"><input type="hidden" name="key" value="default"><button class="quiet" aria-label="Release the key of {{.}}">Release</button></form>{{end}}{{if not .Instances}}<span class="none">Nobody</span>{{end}}</td>
<td data-label="Spent"><div class="budgets">{{range budgets .Entry $.Euros}}{{template "budget" .}}{{end}}</div></td>
<td class="act">{{if ne .Name "none"}}{{template "menu" ((((menu .Name).Item "pencil" (printf "/admin/keys/%s" .Name) "Edit").Item "refresh-cw" (printf "/admin/keys/%s/replace" .Name) "Replace key").Grave "trash-2" (printf "/admin/keys/%s/delete" .Name) "Delete key")}}{{end}}</td>
</tr>{{end}}</tbody></table></div>
<p class="key-to">{{icon "users"}}Team {{icon "user"}}Person</p>
{{if not .Gateway}}<p class="key-to">{{icon "wallet"}}Budgets and spend need the AI gateway.</p>{{else}}{{with rate .Euros}}<p class="key-to">{{icon "wallet"}}Euros are converted from US dollars, {{.}}</p>{{end}}{{end}}{{end}}{{end}}
{{define "chips"}}<div class="chips">{{range .}}<a class="chip" href="/admin/instances/{{.ID}}">{{if .Person}}{{icon "user"}}{{else}}{{icon "users"}}{{end}}{{.Name}}</a>{{end}}</div>{{end}}

{{define "audit"}}{{template "head" "Audit log"}}{{template "admin" .}}
<div class="head"><h1>Audit log</h1><form method="get" action="/admin/audit" role="search" class="tools" autocomplete="off">
{{template "finder" ((finder "person" "Person" "people").Is .Person)}}{{template "finder" ((finder "instance" "Instance" "places").Is .Instance)}}
<button class="quiet">Filter</button>{{if or .Person .Instance}} <a href="/admin/audit">Show everything</a>{{end}}
<datalist id="people">{{range .Users}}<option value="{{.Name}}">{{.Display}}</option>{{end}}</datalist>{{template "places" .}}
</form></div>
{{if .Log}}<div class="plate table"><table class="audit">
<thead><tr><th scope="col">When<span class="nojs"> (UTC)</span></th><th scope="col">What happened</th><th scope="col">As recorded</th></tr></thead>
<tbody>{{range .Log}}<tr><td data-label="When"><small>{{template "time" (clock .At)}}</small></td><td data-label="What"><div>{{template "piece" .Who}} {{template "what" .What}}</div></td><td data-label="Recorded"><div class="items"><span>{{.Actor}}</span> <span>{{.Action}}</span> <span>{{.Target}}</span></div></td></tr>
{{end}}</tbody></table></div>{{else}}{{template "empty" (empty "search" "Nothing found" "Filter by a user name or an instance ID.")}}{{end}}
{{if or .Newer .Older}}<p class="pages">{{with .Newer}}<a href="{{.}}">Newer</a>{{end}} <span>Page {{.Page}}</span> {{with .Older}}<a href="{{.}}">Older</a>{{end}}</p>{{end}}{{end}}
`))
