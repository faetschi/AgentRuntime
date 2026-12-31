package edge

import "html/template"

var _ = template.Must(pages.Parse(`
{{define "admin"}}
<body class="admin">
<a class="skip" href="#content">Skip to the content</a>
<header class="rail">
<p class="brand">{{template "brand"}}</p>
<nav aria-label="Admin">
<a href="/admin"{{if eq .Section ""}} aria-current="page"{{end}}>Overview</a>
<a href="/admin/people"{{if or (eq .Section "people") (eq .Section "new-person")}} aria-current="page"{{end}}>People</a>
<a href="/admin/instances"{{if or (eq .Section "instances") (eq .Section "new-instance")}} aria-current="page"{{end}}>Instances</a>
<a href="/admin/keys"{{if eq .Section "keys"}} aria-current="page"{{end}}>AI keys</a>
<a href="/admin/audit"{{if eq .Section "audit"}} aria-current="page"{{end}}>Audit log</a>
</nav>
<div class="me"><span>{{.Me.Display}}</span> <a href="/admin#words">What the words mean</a> <a href="/">My instances</a>
<form method="post" action="/logout"><button class="quiet">Log out</button></form></div>
</header>
<main id="content">{{end}}

{{define "done"}}{{with .}}<p class="done" role="status">{{.}}</p>{{end}}{{end}}
{{define "err"}}{{with .}}<p class="error">{{.}}</p>{{end}}{{end}}
{{define "alert"}}{{with .}}<p class="error" role="alert">{{.}}</p>{{end}}{{end}}
{{define "failed"}}{{range .}}<div class="error"><strong>The last {{.Action}} started here failed, {{.Ago}}.</strong> {{.Message}}</div>{{end}}{{end}}
{{define "errs"}}{{range $at, $message := .}}<p class="error" role="alert"><strong>That did not work.</strong> {{$message}} <a href="#{{$at}}">Go to the form</a></p>{{end}}{{end}}
{{define "warnings"}}{{with .}}<div class="warn" role="alert"><strong>Careful:</strong>{{range .}}<p>{{.}}</p>{{end}}</div>{{end}}{{end}}
{{define "bar"}}<svg class="bar{{if .Over}} over{{end}}" aria-hidden="true"><rect width="{{.Percent}}%" height="100%"/></svg>{{end}}
{{define "piece"}}{{if .Href}}<a href="{{.Href}}">{{.Text}}</a>{{else}}{{.Text}}{{with .Tag}} <span class="tag">{{.}}</span>{{end}}{{end}}{{end}}
{{define "what"}}{{range .}}{{template "piece" .}}{{end}}{{end}}
{{define "roles"}}<option value="member">member</option><option value="admin">instance admin</option>{{end}}

{{define "overview"}}{{template "head" "Overview"}}{{template "admin" .}}
<h1>Overview</h1>
<dl class="facts">
<div><dt>Running now</dt><dd>{{if .Unknown}}unknown{{else}}{{len .Running}}{{end}} <small>at most {{.Limit}}</small></dd></div>
<div><dt>Instances</dt><dd><a href="/admin/instances">{{.Instances}}</a></dd></div>
<div><dt>People</dt><dd><a href="/admin/people">{{.People}}</a>{{with .Disabled}} <small>{{.}} disabled</small>{{end}}</dd></div>
<div><dt>Disk of the server</dt><dd>{{with .Disk}}{{.Free}} GB free <small>of {{.Total}} GB</small>{{template "bar" .Bar}}{{else}}unknown{{end}}</dd></div>
</dl>
<div class="columns">
<div>
<section class="plate">
{{if .Problems}}<h2>Needs your attention</h2>{{else}}<h2 class="state running">Everything is all right</h2>
<p>The parts of AgentRuntime answer, the disk has room, and no recent action started on these pages failed.</p>{{end}}
{{with .Notices}}<ul class="notices">{{range .}}
<li class="{{.Level}}"><strong>{{.Title}}</strong><p>{{.Text}}{{with .Run}} <code>{{.}}</code>{{end}}</p>
{{with .Links}}<p class="links">{{range .}}{{template "piece" .}} {{end}}</p>{{end}}
{{with .More}}<details><summary>{{len .}} more</summary><p class="links">{{range .}}{{template "piece" .}} {{end}}</p></details>{{end}}</li>{{end}}
</ul>{{end}}
</section>

{{if or .Instances .Running}}<section class="plate">
<h2>Running now</h2>
{{if .Busy}}<p class="links">{{range .Busy}}<a href="/admin/instances/{{.ID}}"><span class="state busy">{{.Job}}: {{.Name}}</span></a> {{end}}</p>{{end}}
{{if .Unknown}}<p>Which instances run is not known right now.</p>{{end}}
{{if .Places}}<p class="sockets" aria-hidden="true">{{range .Running}}<i class="lit"></i>{{end}}{{range .Free}}<i></i>{{end}}</p>
<p class="hint">{{len .Running}} of {{.Places}} places taken. An instance takes one while it runs. It starts when someone opens it, and stops by itself after {{.Idle}} without use.</p>{{end}}
{{with .Running}}<ul class="board">{{range .}}
<li>{{if .Href}}<a href="{{.Href}}">{{.Name}}</a>{{else}}<strong>{{.Name}}</strong>{{end}}<small>{{if .Job}}<span class="state busy">{{.Job}}</span>{{else if .Gone}}<span class="state failed">{{if .Href}}deleted, still running{{else}}unknown, but running{{end}}</span>{{else if .KeepRunning}}kept running{{else}}{{.ID}}{{end}}</small></li>{{end}}
</ul>{{end}}
</section>{{end}}
{{if not .Instances}}<section class="plate">
<h2>Start here</h2>
<ol class="steps">
<li><strong><a href="/admin/new-person">Create the first people</a></strong> With company login you can skip this: they appear here after their first login.</li>
<li><strong><a href="/admin/new-instance">Create an instance</a></strong> One per team, or one per person.</li>
<li><strong>Add members to it</strong> On the instance's page. Then they can open it.</li>
<li><strong><a href="/admin/keys">Check the AI key</a></strong> Without one, the AI in the instance does not answer.</li>
</ol>
</section>{{end}}
</div>

<section class="latest">
<h2>What happened last</h2>
<ol>{{range .Log}}
<li>{{template "piece" .Who}} {{template "what" .What}}<small>{{.Ago}}</small></li>{{else}}
<li>Nothing yet.</li>{{end}}
</ol>
<p><a href="/admin/audit">Whole audit log</a></p>
</section>
</div>

<section id="words">
<h2>What the words mean</h2>
<dl class="words">
<div><dt>Instance</dt><dd>A workspace for a team or one person, where people and AI agents work together. Its members share everything in it. Other instances can't see it.</dd></div>
<div><dt>Running and stopped</dt><dd>A running instance uses memory on the server. It stops by itself after {{.Idle}} without use, and starts when a member opens it, which takes a moment. Files and chats stay.</dd></div>
<div><dt>Keep running</dt><dd>The instance also runs when nobody uses it, and starts again after a crash. Only while the server's disk is low and the instance is over its disk limit does it stop. Turn it on only if something in it must work around the clock: it always takes a place.</dd></div>
<div><dt>AI key</dt><dd>What pays for the AI. <strong>default</strong> is the company's shared key. A <strong>named key</strong> is for some teams. <strong>none</strong> means no company key: the instance uses a plan of its own.</dd></div>
<div><dt>Member, instance admin, platform admin</dt><dd>A member can open the instance. An instance admin can also change its settings, such as an own AI plan. A platform admin sees these admin pages.</dd></div>
<div><dt>Disable and delete</dt><dd>A disabled person can't log in, and can be enabled again. A deleted instance is gone from here, but its files and backups stay on the server.</dd></div>
</dl>
</section>{{end}}

{{define "people"}}{{template "head" "People"}}{{template "admin" .}}
<div class="title"><h1>People</h1> <a class="button" href="/admin/new-person">Create a local user</a></div>
<p class="lead">Everyone with an account here. People with a company account appear by themselves after their first login.</p>
{{template "done" .Done}}
<form method="get" action="/admin/people" role="search" class="row">
<label>Search by name <input type="search" name="q" value="{{.Q}}"></label><button class="quiet">Search</button>{{if .Q}} <a href="/admin/people">Show everyone</a>{{end}}
</form>
{{if .Found}}<table>
<thead><tr><th scope="col">Name</th><th scope="col">Instances</th><th scope="col">Login</th><th scope="col">State</th></tr></thead>
{{range .Groups}}{{if .Rows}}<tbody>
<tr class="group"><th scope="rowgroup" colspan="4">{{.Title}} <span>{{len .Rows}}</span>{{with .Text}} <small>{{.}}</small>{{end}}</th></tr>{{range .Rows}}
<tr>
<td data-label="Name" class="name"><div><a href="/admin/people/{{.Name}}">{{.Display}}</a>{{if .Admin}} <span class="tag">platform admin</span>{{end}}<small>{{.Name}}</small></div></td>
<td data-label="Instances"><div class="items">{{range .In}}<a href="/admin/instances/{{.Instance}}">{{index $.Names .Instance}}</a> {{else}}<span class="none">none</span>{{end}}</div></td>
<td data-label="Login">{{if .Company}}company{{else}}local{{end}}</td>
<td data-label="State"><span class="state {{if .Disabled}}disabled{{else}}enabled{{end}}">{{if .Disabled}}Disabled{{else}}Enabled{{end}}</span></td>
</tr>{{end}}
</tbody>{{end}}{{end}}
</table>{{else}}<p class="empty"><strong>Nobody found.</strong> Search for a part of the user name or the display name.</p>{{end}}{{end}}

{{define "new-person"}}{{template "head" "Create a local user"}}{{template "admin" .}}
<p class="crumb"><a href="/admin/people">People</a></p>
<h1>Create a local user</h1>
<p class="lead">For someone without a company account. They log in with this user name and password. Afterwards, add them to an instance: until then they see nothing.</p>
{{if .LocalOff}}<p class="warn">Password login is turned off, so a local user can't log in.</p>{{end}}
<form method="post" action="/admin/people" class="narrow">
{{template "alert" .Error}}
<label>User name <input name="name" value="{{.F.Get "name"}}" required maxlength="64" autocapitalize="none" autocomplete="off" aria-describedby="name-help"></label>
<p class="hint" id="name-help">Letters without accents, digits and . _ @ + - only. It can't be changed later.</p>
<label>Display name (optional) <input name="display" value="{{.F.Get "display"}}" maxlength="80" autocomplete="off"></label>
<label>Password, at least 12 characters <input type="password" name="password" required autocomplete="new-password"></label>
<label>Password again <input type="password" name="again" required autocomplete="new-password"></label>
<p class="buttons"><button>Create user</button> <a href="/admin/people">Cancel</a></p>
</form>{{end}}

{{define "person"}}{{template "head" .P.Display}}{{template "admin" .}}
<p class="crumb"><a href="/admin/people">People</a></p>
<h1>{{.P.Display}}</h1>
<p class="lead">User name <strong>{{.P.Name}}</strong></p>
{{template "done" .Done}}{{template "errs" .Err}}
<dl class="facts">
<div><dt>State</dt><dd><span class="state {{if or .P.Disabled .LoginOff}}disabled{{else}}enabled{{end}}">{{if .P.Disabled}}Disabled{{else}}Enabled{{end}}</span><small>{{if .P.Disabled}}can't log in{{else if .LoginOff}}can't log in: {{.LoginOff}}{{else}}can log in{{end}}</small></dd></div>
<div><dt>Login</dt><dd>{{if .P.Company}}Company<small>with the company account</small>{{else}}Local<small>with a password set here</small>{{end}}</dd></div>
<div><dt>Instances</dt><dd>{{len .P.In}}</dd></div>
<div><dt>Platform admin</dt><dd>{{if .P.Admin}}Yes<small>sees these admin pages</small>{{else}}No{{end}}</dd></div>
</dl>

<section class="sheet" id="add">
<div><h2>Instances</h2><p>What {{.P.Display}} can open. An instance admin can also change the instance's settings.</p></div>
<div>
{{if .P.In}}<table>
<thead><tr><th scope="col">Instance</th><th scope="col">Role</th><th scope="col"><span class="hidden">Action</span></th></tr></thead>
<tbody>{{range .P.In}}<tr>
<td data-label="Instance" class="name"><div><a href="/admin/instances/{{.Instance}}">{{index $.Names .Instance}}</a><small>{{.Instance}}</small></div></td>
<td data-label="Role">{{if .Admin}}instance admin{{else}}member{{end}}</td>
<td class="act"><a class="danger" href="/admin/instances/{{.Instance}}/members/{{.User}}/remove?from=person" aria-label="Remove from {{index $.Names .Instance}}">Remove…</a></td>
</tr>{{end}}</tbody>
</table>{{else}}<p class="empty"><strong>In no instance yet.</strong> There is nothing here that {{.P.Display}} can open.</p>{{end}}
{{template "err" (index .Err "add")}}
{{if .Others}}<form method="post" action="/admin/people/{{.P.Name}}/instances" class="row">
<label>Add to instance <select name="instance">{{range .Others}}<option value="{{.ID}}">{{.Name}} ({{.ID}})</option>{{end}}</select></label>
<label>Role <select name="role">{{template "roles"}}</select></label>
<button>Add</button>
</form>{{end}}
</div>
</section>

{{if not .P.Company}}<section class="sheet" id="password">
<div><h2>New password</h2><p>{{if .P.Admin}}So that a stolen browser session can't take over an admin, this is done on the server.{{else}}They are logged out at once and need the new password to come back.{{if .LoginOff}} Password login is turned off, so they can't log in with it now.{{end}}{{end}}</p></div>
<div>{{template "err" (index .Err "password")}}
{{if .P.Admin}}<p>A platform admin's password is set by command only: <code>agentruntime user passwd {{.P.Name}}</code></p>{{else}}
<form method="post" action="/admin/people/{{.P.Name}}/password" class="narrow">
<label>New password, at least 12 characters <input type="password" name="password" required autocomplete="new-password"></label>
<label>New password again <input type="password" name="again" required autocomplete="new-password"></label>
<button class="quiet">Set password</button>
</form>{{end}}</div>
</section>{{end}}

<section class="sheet">
<div><h2>Platform admin</h2><p>Sees these admin pages and can change everything here.</p></div>
<div><p>Set by command only: <code>agentruntime user admin {{.P.Name}} {{if .P.Admin}}off{{else}}on{{end}}</code></p></div>
</section>

<section class="sheet{{if not .P.Disabled}} grave{{end}}" id="state">
<div><h2>Access</h2></div>
<div>{{template "err" (index .Err "state")}}
{{if .P.Disabled}}<p>{{.P.Display}} can't log in. {{if .LoginOff}}Also once enabled: {{.LoginOff}}.{{else}}Once enabled, they can open the instances above again.{{end}}</p>
{{if .P.Admin}}<p>A disabled platform admin is enabled by command only: <code>agentruntime user enable {{.P.Name}}</code></p>
{{else}}<form method="post" action="/admin/people/{{.P.Name}}/enable"><button class="quiet">Enable</button></form>{{end}}
{{else if .Self}}<p>This is you. You can't disable yourself.</p>
{{else}}<p>Disabling logs {{.P.Display}} out at once and keeps them out. Nothing is deleted, and you can enable them again{{if .P.Admin}} by command{{end}}.</p>
<p><a class="button danger" href="/admin/people/{{.P.Name}}/disable">Disable {{.P.Display}}…</a></p>{{end}}</div>
</section>{{end}}

{{define "disable"}}{{template "head" "Disable"}}{{template "admin" .}}
<p class="crumb"><a href="/admin/people">People</a> <a href="/admin/people/{{.P.Name}}">{{.P.Display}}</a></p>
<h1>Disable {{.P.Name}}?</h1>
{{if .Self}}<p class="error">You can't disable yourself.</p>
<p><a href="/admin/people/{{.P.Name}}">Back</a></p>{{else}}
<form method="post" action="/admin/people/{{.P.Name}}/disable" class="plate narrow">
{{template "warnings" .Warnings}}
<dl class="after">
<div><dt>Ends</dt><dd>{{.P.Display}} is logged out at once and can't log in.</dd></div>
<div><dt>Restarts</dt><dd>Their running instances restart, so nothing they left running goes on. Others there are back after a moment, but running agent tasks are interrupted.</dd></div>
<div><dt>Stays</dt><dd>Their files, chats and memberships. You can enable them again{{if .P.Admin}} by command{{end}}.</dd></div>
</dl>
<label class="check"><input type="checkbox" name="no-restart" value="1"> Don't restart. What they left running then goes on.</label>
<p class="buttons"><button class="danger">Disable</button> <a href="/admin/people/{{.P.Name}}">Cancel</a></p>
</form>{{end}}{{end}}

{{define "remove"}}{{template "head" "Remove"}}{{template "admin" .}}
<p class="crumb"><a href="/admin/instances">Instances</a> <a href="/admin/instances/{{.ID}}">{{.ID}}</a></p>
<h1>Remove {{.User}} from the instance “{{.ID}}”?</h1>
<form method="post" action="/admin/instances/{{.ID}}/members/{{.User}}/remove" class="plate narrow">
{{template "warnings" .Warnings}}
<input type="hidden" name="from" value="{{.From}}">
<dl class="after">
<div><dt>Ends</dt><dd>{{.User}} can't open this instance any more.</dd></div>
<div><dt>Restarts</dt><dd>The instance restarts if it is running, so nothing they left running goes on. The others are back after a moment, but running agent tasks are interrupted.</dd></div>
<div><dt>Stays</dt><dd>All files and chats in the instance, also theirs. You can add them again.</dd></div>
</dl>
<label class="check"><input type="checkbox" name="no-restart" value="1"> Don't restart, for someone who just changes teams. What they left running then goes on.</label>
<p class="buttons"><button class="danger">Remove</button> <a href="{{if eq .From "person"}}/admin/people/{{.User}}{{else}}/admin/instances/{{.ID}}{{end}}">Cancel</a></p>
</form>{{end}}

{{define "demote"}}{{template "head" "Change role"}}{{template "admin" .}}
<p class="crumb"><a href="/admin/instances">Instances</a> <a href="/admin/instances/{{.ID}}">{{.ID}}</a></p>
<h1>Make {{.User}} a plain member of the instance “{{.ID}}”?</h1>
<form method="post" action="/admin/instances/{{.ID}}/members" class="plate narrow">
{{template "warnings" .Warnings}}
<p>Then nobody in it can change its settings, such as an own AI plan. The members can go on working.</p>
<input type="hidden" name="user" value="{{.User}}"><input type="hidden" name="role" value="member"><input type="hidden" name="confirm" value="yes">
<p class="buttons"><button class="danger">Change role</button> <a href="/admin/instances/{{.ID}}">Cancel</a></p>
</form>{{end}}

{{define "instances"}}{{template "head" "Instances"}}{{template "admin" .}}
<div class="title"><h1>Instances</h1> <a class="button" href="/admin/new-instance">Create an instance</a></div>
<p class="lead">An instance is a workspace for a team or one person. It starts when a member opens it and stops by itself when nobody uses it.</p>
{{if .Count}}<table>
<thead><tr><th scope="col">Instance</th><th scope="col">State</th><th scope="col">Members</th><th scope="col">AI key</th><th scope="col">Disk used</th><th scope="col">Disk limit</th></tr></thead>
{{range .Groups}}{{if .Rows}}<tbody>
<tr class="group"><th scope="rowgroup" colspan="6">{{if eq .State "running"}}Running{{else if eq .State "stopped"}}Stopped{{else}}State unknown{{end}} <span>{{len .Rows}}</span></th></tr>{{range .Rows}}
<tr>
<td data-label="Instance" class="name"><div><a href="/admin/instances/{{.ID}}">{{.Name}}</a><small>{{.ID}}</small></div></td>
<td data-label="State"><div>{{if .Job}}<span class="state busy">{{.Job}}</span>{{else}}{{template "state" .State}}{{end}}{{if .KeepRunning}}<small>keep running is on</small>{{end}}</div></td>
<td data-label="Members"><div class="items">{{range $n, $m := .Members}}{{if lt $n 4}}<a href="/admin/people/{{.User}}">{{index $.Names .User}}</a> {{end}}{{else}}<span class="none">none</span>{{end}}{{if gt (len .Members) 4}}<a href="/admin/instances/{{.ID}}#member">all {{len .Members}}</a>{{end}}</div></td>
<td data-label="AI key">{{.Key}}</td>
<td data-label="Disk used"><div>{{.Disk.Home.Text}}{{with .Disk.Tmp.Text}} <span class="none">+ {{.}} temporary</span>{{end}}{{if .Disk.Limit}}{{template "bar" .Disk.Home}}{{end}}</div></td>
<td data-label="Limit"><div>{{with .Disk.Limit}}{{.}}{{else}}none{{end}}{{with .Disk.Enforced}}<small>{{.}}</small>{{end}}</div></td>
</tr>{{end}}
</tbody>{{end}}{{end}}
</table>
<p class="hint">{{.Measured}} The limit applies to an instance's files and to its temporary files, each on its own. Where it is not enforced, writing more works, but the instance is stopped if the server's disk runs low.</p>
{{else}}<p class="empty"><strong>No instances yet.</strong> Create one for your first team, then add its members. They can open it at once.</p>{{end}}{{end}}

{{define "new-instance"}}{{template "head" "Create an instance"}}{{template "admin" .}}
<p class="crumb"><a href="/admin/instances">Instances</a></p>
<h1>Create an instance</h1>
<p class="lead">A new, empty workspace. Afterwards, add its members on its page. It uses the default AI key until you change that.</p>
<form method="post" action="/admin/instances" class="narrow">
{{template "alert" .Error}}
<label>ID <input name="id" value="{{.F.Get "id"}}" required maxlength="30" autocapitalize="none" autocomplete="off" aria-describedby="id-help"></label>
<p class="hint" id="id-help">Short, such as legal: a-z, 0-9 and -, at most 30. It becomes part of the address and can't be changed.</p>
<label>Name (optional) <input name="name" value="{{.F.Get "name"}}" maxlength="80" autocomplete="off" aria-describedby="shown-help"></label>
<p class="hint" id="shown-help">What people see, such as Legal department. You can change it any time.</p>
<label class="check"><input type="checkbox" name="reuse" value="1"{{if .F.Get "reuse"}} checked{{end}} aria-describedby="reuse-help"> Use an old ID again</label>
<p class="hint" id="reuse-help">Only needed for the ID of a deleted instance. Its data and backups still exist, and the new members can read them. If it was deleted by command, check the AI keys page: it may still have a key assigned.</p>
<p class="buttons"><button>Create instance</button> <a href="/admin/instances">Cancel</a></p>
</form>{{end}}

{{define "jobs"}}{{if .Jobs}}<section class="sheet">
<div><h2>Recent actions</h2><p>What was started from these pages. It goes on if you close the browser.</p></div>
<table>
<thead><tr><th scope="col">Action</th><th scope="col">State</th><th scope="col">Result</th><th scope="col">By, when (UTC)</th></tr></thead>
<tbody>{{range .Jobs}}<tr><td data-label="Action">{{.Action}}</td><td data-label="State"><span class="state {{if eq .State "failed"}}failed{{else if eq .State "done"}}ok{{else}}busy{{end}}">{{.State}}</span></td><td data-label="Result">{{.Message}}</td><td data-label="By"><div>{{.Actor}}<small>{{.At}}</small></div></td></tr>
{{end}}</tbody>
</table>
</section>{{end}}{{end}}

{{define "working"}}{{if .Busy}}<p class="working" role="status"><span class="state busy">Still working.</span> {{with index .Jobs 0}}The {{.Action}} was started by {{.Actor}}, {{.Ago}}.{{end}} <a href="">Check again</a></p>{{end}}{{end}}

{{define "instance"}}{{template "head" .I.Name}}{{template "admin" .}}
<p class="crumb"><a href="/admin/instances">Instances</a></p>
<h1>{{.I.Name}}</h1>
<p class="lead">ID <strong>{{.I.ID}}</strong>, address <span class="address">{{.I.ID}}.{{.Host}}</span></p>
{{template "done" .Done}}{{template "errs" .Err}}{{template "working" .}}
{{template "failed" .Failed}}
<dl class="facts">
<div><dt>State</dt><dd>{{if .I.Job}}<span class="state busy">{{.I.Job}}</span>{{else}}{{template "state" .I.State}}<small>{{if .I.KeepRunning}}keep running is on{{else if eq .I.State "running"}}stops after {{.Idle}} without use{{else if eq .I.State "stopped"}}starts when a member opens it{{else}}the server does not answer{{end}}</small>{{end}}</dd></div>
<div><dt>Members</dt><dd><a href="#member">{{len .I.Members}}</a></dd></div>
<div><dt>AI key</dt><dd><a href="#key">{{.I.Key}}</a></dd></div>
<div><dt>Disk used</dt><dd><a href="#disk">{{.I.Disk.Home.Text}}</a>{{with .I.Disk.Limit}} <small>of {{.}}</small>{{end}}{{if .I.Disk.Limit}}{{template "bar" .I.Disk.Home}}{{end}}</dd></div>
</dl>

<section class="sheet" id="member">
<div><h2>Members</h2><p>Who can open this instance. They share all files, chats and agents in it. An instance admin can also change its settings.</p></div>
<div>
{{if .I.Members}}<table>
<thead><tr><th scope="col">Name</th><th scope="col">Role</th><th scope="col"><span class="hidden">Action</span></th></tr></thead>
<tbody>{{range .I.Members}}<tr>
<td data-label="Name" class="name"><div><a href="/admin/people/{{.User}}">{{index $.Names .User}}</a>{{if .Disabled}} <span class="tag">disabled</span>{{end}}<small>{{.User}}</small></div></td>
<td data-label="Role"><form method="post" action="/admin/instances/{{.Instance}}/members" class="row"><input type="hidden" name="user" value="{{.User}}">
<select name="role" aria-label="Role of {{.User}}"><option value="member">member</option><option value="admin"{{if .Admin}} selected{{end}}>instance admin</option></select><button class="quiet" aria-label="Save role of {{.User}}">Save</button></form></td>
<td class="act"><a class="danger" href="/admin/instances/{{.Instance}}/members/{{.User}}/remove" aria-label="Remove {{.User}}">Remove…</a></td>
</tr>{{end}}</tbody>
</table>{{else}}<p class="empty"><strong>No members yet.</strong> Nobody can open this instance until you add someone.</p>{{end}}
{{template "err" (index .Err "member")}}
{{if .Others}}<form method="post" action="/admin/instances/{{.I.ID}}/members" class="row">
<label>Add member <select name="user">{{range .Others}}<option value="{{.Name}}">{{.Display}}{{if ne .Display .Name}} ({{.Name}}){{end}}{{if .Disabled}} (disabled){{end}}</option>{{end}}</select></label>
<label>Role <select name="role">{{template "roles"}}</select></label>
<button>Add</button>
</form>{{end}}
</div>
</section>

<section class="sheet" id="key">
<div><h2>AI key</h2><p>What pays for the AI in this instance.</p></div>
<div>{{template "err" (index .Err "key")}}
{{if .KeysDown}}<p class="error">The AI keys can't be read right now.</p>{{else}}
<p><strong>Uses: {{.I.Key}}</strong></p>
<form method="post" action="/admin/instances/{{.I.ID}}/key" class="row">
<label>Key <select name="key" aria-describedby="key-help"><option value="default">default</option><option value="none"{{if eq .I.Key "none"}} selected{{end}}>none (own plan)</option>
{{range .Keys}}{{if ne .Name "none"}}<option value="{{.Name}}"{{if eq .Name $.I.Key}} selected{{end}}>{{.Name}} ({{.Provider}})</option>{{end}}{{end}}</select></label>
<button class="quiet">Assign</button>
</form>
<p class="hint" id="key-help"><strong>default</strong> is the company's shared key. <strong>none</strong> means no company key: an instance admin adds a plan of their own in Pi Roam, under Models → Add provider. After changing to another provider or to none, stop the instance and open it again.</p>{{end}}</div>
</section>

<section class="sheet" id="disk">
<div><h2>Disk</h2><p>{{.Measured}}</p></div>
<div><dl class="disk">
<div><dt>Files and chats</dt><dd>{{.I.Disk.Home.Text}}{{with .I.Disk.Limit}} of {{.}}{{end}}</dd>{{if .I.Disk.Limit}}<dd aria-hidden="true">{{template "bar" .I.Disk.Home}}</dd>{{end}}</div>
{{if .I.Disk.Tmp.Text}}<div><dt>Temporary files (/tmp)</dt><dd>{{.I.Disk.Tmp.Text}}{{with .I.Disk.Limit}} of {{.}}{{end}}</dd>{{if .I.Disk.Limit}}<dd aria-hidden="true">{{template "bar" .I.Disk.Tmp}}</dd>{{end}}</div>{{end}}
</dl>
{{with .I.Disk.Enforced}}<p class="hint">The limit is {{.}}. {{if eq . "not enforced"}}Writing more works, but if the server's disk runs low, an instance over its limit is stopped.{{else}}Writing more fails.{{end}} To make room, its members delete files in it. If it does not start because the server's disk is low, make room on the server first.</p>{{end}}</div>
</section>

<section class="sheet" id="job">
<div><h2>Run, stop, back up</h2><p>Stopping and backing up interrupt whoever is working in the instance. Files and chats always stay.</p></div>
<div>{{template "err" (index .Err "job")}}
<dl class="actions">
<div><dt><form method="post" action="/admin/instances/{{.I.ID}}/stop"><button class="quiet">Stop</button></form></dt>
<dd>Ends every program and agent task in it. {{if .I.KeepRunning}}It starts again by itself, because keep running is on.{{else}}It starts again when a member opens it.{{end}}</dd></div>
<div><dt><form method="post" action="/admin/instances/{{.I.ID}}/backup"><button class="quiet">Back up now</button></form></dt>
<dd>Stops the instance while it saves all its files, then starts it again if it was running. The backup stays on this server until you copy it away.</dd></div>
<div><dt><form method="post" action="/admin/instances/{{.I.ID}}/keep-running"><input type="hidden" name="on" value="{{if .I.KeepRunning}}off{{else}}on{{end}}"><button class="quiet">Turn keep running {{if .I.KeepRunning}}off{{else}}on{{end}}</button></form></dt>
<dd>{{if .I.KeepRunning}}It is on: the instance also runs when nobody uses it, starts again after a stop or crash, and always takes one of the places for running instances. Only while the server's disk is low and it is over its disk limit is it stopped.{{else}}It is off: the instance stops after {{.Idle}} without use. Turned on, it also runs when nobody uses it, for work around the clock, and always takes one of the places for running instances.{{end}}</dd></div>
</dl>
<p class="hint">To restore a backup, run this on the server with the backup's file name. It replaces what is in the instance now.<br><code>docker exec -it agentruntime-edge agentruntime instance restore {{.I.ID}} &lt;file&gt;</code></p></div>
</section>

{{template "jobs" .}}

<section class="sheet" id="rename">
<div><h2>Name</h2><p>What people see. The ID and the address stay.</p></div>
<div>{{template "err" (index .Err "rename")}}
<form method="post" action="/admin/instances/{{.I.ID}}/rename" class="row">
<label>Name <input name="name" value="{{.Name}}" required maxlength="80" autocomplete="off"></label>
<button class="quiet">Rename</button>
</form></div>
</section>

<section class="sheet grave">
<div><h2>Delete</h2></div>
<div><p>Its members can't open it any more, and it disappears from here. Its files and backups stay on the server until someone removes them there.</p>
<p><a class="button danger" href="/admin/instances/{{.I.ID}}/delete">Delete {{.I.Name}}…</a></p></div>
</section>{{end}}

{{define "deleted"}}{{template "head" "Deleted"}}{{template "admin" .}}
<p class="crumb"><a href="/admin/instances">Instances</a></p>
<h1>The instance “{{.ID}}” was deleted</h1>
{{template "done" .Done}}{{template "working" .}}{{template "failed" .Failed}}
<p>Its data and backups are still on the server.</p>
{{if not .Busy}}<p>If its container is still there, <a href="/admin/instances/{{.ID}}/delete">delete it again</a>.</p>{{end}}
{{template "jobs" .}}{{end}}

{{define "delete"}}{{template "head" "Delete"}}{{template "admin" .}}
<p class="crumb"><a href="/admin/instances">Instances</a> <a href="/admin/instances/{{.ID}}">{{.ID}}</a></p>
<h1>Delete the instance “{{.ID}}”?</h1>
<form method="post" action="/admin/instances/{{.ID}}/delete" class="plate narrow">
{{template "alert" .Error}}
<dl class="after">
<div><dt>Ends</dt><dd>The instance, its list of members, its AI key assignment and its container are removed. Whatever runs in it stops.</dd></div>
<div><dt>Stays</dt><dd>Its data, in a Docker volume whose name begins with <code>ar-v-{{.ID}}</code>, and its backups. To get at them again, create an instance with the same ID.</dd></div>
</dl>
<label>Type “{{.ID}}” to confirm <input name="confirm" required autocapitalize="none" autocomplete="off"></label>
<p class="buttons"><button class="danger">Delete</button> <a href="/admin/instances/{{.ID}}">Cancel</a></p>
</form>{{end}}

{{define "keys"}}{{template "head" "AI keys"}}{{template "admin" .}}
<h1>AI keys</h1>
<p class="lead">A key pays for the AI. Each instance uses one, and a key can serve many instances. This page shows names only, never a real key.</p>
{{template "done" .Done}}
{{if .KeysDown}}<p class="error" role="alert">The AI keys can't be read right now. To see why, run this on the server: <code>docker logs agentruntime-egress</code></p>{{else}}
<table>
<thead><tr><th scope="col">Key</th><th scope="col">Provider</th><th scope="col">Used by</th></tr></thead>
<tbody><tr>
<td data-label="Key" class="name"><div>default<small>the company's shared key</small></div></td><td data-label="Provider">{{with .Listing.DefaultProvider}}{{.}}{{else}}<div><span class="state failed">not set</span><small>no AI in the instances that use it</small></div>{{end}}</td><td data-label="Used by">all others</td>
</tr>{{range .Listing.Keys}}<tr>
<td data-label="Key" class="name"><div>{{.Name}}{{if eq .Name "none"}}<small>no company key</small>{{end}}</div></td><td data-label="Provider"><div>{{if .Provider}}{{.Provider}}{{else}}own plan{{end}}{{range .Use}}<small>{{.}}</small>{{end}}</div></td>
<td data-label="Used by"><div class="items">{{range .Instances}}{{if index $.Known .}}<a href="/admin/instances/{{.}}">{{index $.Known .}}</a> {{else}}<form method="post" action="/admin/keys" class="row"><span>{{.}} (no such instance)</span><input type="hidden" name="instance" value="{{.}}"><input type="hidden" name="key" value="default"><button class="quiet" aria-label="Release the key of {{.}}">Release</button></form>{{end}}{{else}}<span class="none">none</span>{{end}}</div></td>
</tr>{{end}}</tbody>
</table>
<section class="sheet">
<div><h2>Assign a key</h2><p><strong>default</strong> gives an instance the shared key again. With <strong>none</strong>, it uses a plan of its own.</p></div>
<div>{{template "alert" .Error}}
{{if .Instances}}<form method="post" action="/admin/keys" class="row">
<label>Instance <select name="instance">{{range .Instances}}<option value="{{.ID}}"{{if eq .ID ($.F.Get "instance")}} selected{{end}}>{{.Name}} ({{.ID}})</option>{{end}}</select></label>
<label>Key <select name="key"><option value="default">default</option><option value="none">none (own plan)</option>
{{range .Listing.Keys}}{{if ne .Name "none"}}<option value="{{.Name}}">{{.Name}} ({{.Provider}})</option>{{end}}{{end}}</select></label>
<button>Assign</button>
</form>
<p class="hint">After changing to another provider or to none, stop the instance and open it again.</p>{{else}}<p class="empty"><strong>No instances yet.</strong> <a href="/admin/new-instance">Create an instance</a> first.</p>{{end}}</div>
</section>{{end}}
<section class="sheet">
<div><h2>Add or remove keys</h2><p>By command only, so a real key never passes through this page.</p></div>
<div><p>On the server:</p>
<p><code>docker exec -it agentruntime-egress agentruntime key add &lt;name&gt;</code></p>
<p>For another provider add <code>--provider opencode-go</code> or <code>--provider anthropic</code>. To delete a key, use <code>key remove &lt;name&gt;</code>.</p></div>
</section>{{end}}

{{define "audit"}}{{template "head" "Audit log"}}{{template "admin" .}}
<h1>Audit log</h1>
<p class="lead">Who did what, newest first. AgentRuntime itself is in it too, for example when it stops an unused instance.</p>
<form method="get" action="/admin/audit" role="search" class="row">
<label>Person <input name="person" value="{{.Person}}" list="people" autocapitalize="none"></label>
<label>Instance <input name="instance" value="{{.Instance}}" list="instances" autocapitalize="none"></label>
<button class="quiet">Filter</button>{{if or .Person .Instance}} <a href="/admin/audit">Show everything</a>{{end}}
<datalist id="people">{{range .Users}}<option value="{{.Name}}">{{.Display}}</option>{{end}}</datalist>
<datalist id="instances">{{range .Instances}}<option value="{{.ID}}">{{.Name}}</option>{{end}}</datalist>
</form>
{{if .Log}}<table>
<thead><tr><th scope="col">When (UTC)</th><th scope="col">What happened</th><th scope="col">As recorded</th></tr></thead>
<tbody>{{range .Log}}<tr><td data-label="When">{{.At}}</td><td data-label="What"><div>{{template "piece" .Who}} {{template "what" .What}}</div></td><td data-label="Recorded"><div class="items"><span>{{.Actor}}</span> <span>{{.Action}}</span> <span>{{.Target}}</span></div></td></tr>
{{end}}</tbody>
</table>{{else}}<p class="empty"><strong>Nothing found.</strong> Filter by a user name or an instance ID.</p>{{end}}
<p class="pages">{{with .Newer}}<a href="{{.}}">Newer</a>{{end}} <span>Page {{.Page}}</span> {{with .Older}}<a href="{{.}}">Older</a>{{end}}</p>{{end}}
`))
