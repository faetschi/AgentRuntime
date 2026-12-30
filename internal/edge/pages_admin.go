package edge

import "html/template"

var _ = template.Must(pages.Parse(`
{{define "admin"}}{{template "head"}}
<nav class="admin" aria-label="Admin"><a href="/admin">Overview</a> <a href="/admin/people">People</a> <a href="/admin/instances">Instances</a> <a href="/admin/keys">AI keys</a> <a href="/admin/audit">Audit log</a> <a href="/">My instances</a></nav>{{end}}

{{define "done"}}{{with .}}<p class="done" role="status">{{.}}</p>{{end}}{{end}}
{{define "err"}}{{with .}}<p class="error" role="alert">{{.}}</p>{{end}}{{end}}
{{define "warnings"}}{{with .}}<div class="warn" role="alert"><strong>Careful:</strong>{{range .}}<p>{{.}}</p>{{end}}</div>{{end}}{{end}}

{{define "log"}}<table>
<thead><tr><th scope="col">When (UTC)</th><th scope="col">Who</th><th scope="col">What</th><th scope="col">About</th></tr></thead>
<tbody>{{range .}}<tr><td data-label="When">{{.At}}</td><td data-label="Who">{{.Actor}}</td><td data-label="What">{{.Action}}</td><td data-label="About">{{.Target}}</td></tr>
{{else}}<tr><td>Nothing yet.</td></tr>{{end}}</tbody>
</table>{{end}}

{{define "overview"}}{{template "admin"}}
<h1>Overview</h1>
{{with .Disk}}<p class="warn" role="alert">{{.}}</p>{{end}}
{{with .Unmeasured}}<p class="warn" role="alert">These running instances could not be measured, so they are not stopped if they are over their disk limit: {{range .}}<a class="item" href="/admin/instances/{{.}}">{{.}}</a> {{end}}</p>{{end}}
<dl>
<div><dt>People</dt><dd>{{.People}}{{with .Disabled}} <small>{{.}} disabled</small>{{end}}</dd></div>
<div><dt>Instances running</dt><dd>{{.Running}} <small>at most {{.Limit}}{{with .Unknown}}, {{.}} unknown{{end}}</small></dd></div>
<div><dt>Instances</dt><dd>{{.Instances}}</dd></div>
</dl>
<h2>Latest in the audit log</h2>
{{template "log" .Log}}
<p><a href="/admin/audit">Whole audit log</a></p>{{end}}

{{define "people"}}{{template "admin"}}
<h1>People</h1>
{{template "done" .Done}}
<p><a href="/admin/new-person">Create a local user</a></p>
<form method="get" action="/admin/people" role="search" class="row">
<label>Search by name <input type="search" name="q" value="{{.Q}}"></label><button>Search</button>
</form>
<table>
<thead><tr><th scope="col">Name</th><th scope="col">Login</th><th scope="col">State</th><th scope="col">Instances</th></tr></thead>
<tbody>{{range .Rows}}<tr>
<td data-label="Name"><div><a href="/admin/people/{{.Name}}">{{.Name}}</a>{{if .Admin}} <span class="tag">platform admin</span>{{end}}<small>{{.Display}}</small></div></td>
<td data-label="Login">{{if .Company}}company{{else}}local{{end}}</td>
<td data-label="State">{{if .Disabled}}disabled{{else}}enabled{{end}}</td>
<td data-label="Instances"><div>{{range .In}}<a class="item" href="/admin/instances/{{.Instance}}">{{.Instance}}</a> {{else}}none{{end}}</div></td>
</tr>{{else}}<tr><td>Nobody found.</td></tr>{{end}}</tbody>
</table>{{end}}

{{define "new-person"}}{{template "admin"}}
<h1>Create a local user</h1>
{{if .LocalOff}}<p class="warn">Password login is turned off, so a local user can't log in.</p>{{end}}
{{template "err" .Error}}
<form method="post" action="/admin/people" class="narrow">
<label>User name <input name="name" value="{{.F.Get "name"}}" required maxlength="64" autocapitalize="none" autocomplete="off"></label>
<label>Display name (optional) <input name="display" value="{{.F.Get "display"}}" maxlength="80" autocomplete="off"></label>
<label>Password, at least 12 characters <input type="password" name="password" required autocomplete="new-password"></label>
<label>Password again <input type="password" name="again" required autocomplete="new-password"></label>
<button>Create user</button>
</form>{{end}}

{{define "person"}}{{template "admin"}}
<h1>{{.P.Display}}</h1>
<p>{{.P.Name}} · {{if .P.Company}}company login{{else}}local login{{end}} · {{if .P.Disabled}}disabled{{else}}enabled{{end}}{{if .P.Admin}} · platform admin{{end}}</p>
{{template "done" .Done}}
<p><small>Platform admins are set by command only: <code>agentruntime user admin {{.P.Name}} {{if .P.Admin}}off{{else}}on{{end}}</code></small></p>

<h2>Instances</h2>
<table>
<thead><tr><th scope="col">Instance</th><th scope="col">Role</th><th scope="col">Action</th></tr></thead>
<tbody>{{range .P.In}}<tr>
<td data-label="Instance"><a href="/admin/instances/{{.Instance}}">{{.Instance}}</a></td>
<td data-label="Role">{{if .Admin}}instance admin{{else}}member{{end}}</td>
<td data-label="Action"><a href="/admin/instances/{{.Instance}}/members/{{.User}}/remove?from=person" aria-label="Remove from {{.Instance}}">Remove…</a></td>
</tr>{{else}}<tr><td>Not in any instance.</td></tr>{{end}}</tbody>
</table>
{{template "err" (index .Err "add")}}
{{if .Others}}<form method="post" action="/admin/people/{{.P.Name}}/instances" class="row">
<label>Add to instance <select name="instance">{{range .Others}}<option value="{{.ID}}">{{.ID}} ({{.Name}})</option>{{end}}</select></label>
<label>Role <select name="role"><option value="member">member</option><option value="admin">instance admin</option></select></label>
<button>Add</button>
</form>{{end}}

{{if not .P.Company}}<h2>New password</h2>
{{template "err" (index .Err "password")}}
{{if .P.Admin}}<p>A platform admin's password is set by command only: <code>agentruntime user passwd {{.P.Name}}</code></p>{{else}}
<form method="post" action="/admin/people/{{.P.Name}}/password" class="narrow">
<label>New password, at least 12 characters <input type="password" name="password" required autocomplete="new-password"></label>
<label>New password again <input type="password" name="again" required autocomplete="new-password"></label>
<button>Set password</button>
</form>{{end}}{{end}}

<h2>Access</h2>
{{template "err" (index .Err "state")}}
{{if .P.Disabled}}{{if .P.Admin}}<p>A disabled platform admin is enabled by command only: <code>agentruntime user enable {{.P.Name}}</code></p>
{{else}}<form method="post" action="/admin/people/{{.P.Name}}/enable"><button>Enable</button></form>{{end}}
{{else if .Self}}<p>This is you. You can't disable yourself.</p>
{{else}}<p><a href="/admin/people/{{.P.Name}}/disable">Disable {{.P.Name}}…</a></p>{{end}}{{end}}

{{define "disable"}}{{template "admin"}}
<h1>Disable {{.P.Name}}?</h1>
{{if .Self}}<p class="error">You can't disable yourself.</p>{{else}}
<p>{{.P.Display}} is logged out at once and can't log in.</p>
{{template "warnings" .Warnings}}
<form method="post" action="/admin/people/{{.P.Name}}/disable">
<p>Their running instances restart, so nothing they left running goes on. Others there are back after about 20 seconds, but running agent tasks are interrupted.</p>
<label class="check"><input type="checkbox" name="no-restart" value="1"> Don't restart</label>
<button class="danger">Disable</button>
</form>{{end}}
<p><a href="/admin/people/{{.P.Name}}">Cancel</a></p>{{end}}

{{define "remove"}}{{template "admin"}}
<h1>Remove {{.User}} from {{.ID}}?</h1>
{{template "warnings" .Warnings}}
<form method="post" action="/admin/instances/{{.ID}}/members/{{.User}}/remove">
<input type="hidden" name="from" value="{{.From}}">
<p>The instance restarts if it is running, so nothing they left running goes on. The others are back after about 20 seconds, but running agent tasks are interrupted.</p>
<label class="check"><input type="checkbox" name="no-restart" value="1"> Don't restart, for someone who just changes teams</label>
<button class="danger">Remove</button>
</form>
<p><a href="/admin/instances/{{.ID}}">Cancel</a></p>{{end}}

{{define "demote"}}{{template "admin"}}
<h1>Make {{.User}} a member of {{.ID}}?</h1>
{{template "warnings" .Warnings}}
<form method="post" action="/admin/instances/{{.ID}}/members">
<input type="hidden" name="user" value="{{.User}}"><input type="hidden" name="role" value="member"><input type="hidden" name="confirm" value="yes">
<button class="danger">Change role</button>
</form>
<p><a href="/admin/instances/{{.ID}}">Cancel</a></p>{{end}}

{{define "instances"}}{{template "admin"}}
<h1>Instances</h1>
<p><a href="/admin/new-instance">Create an instance</a></p>
<table>
<thead><tr><th scope="col">Instance</th><th scope="col">State</th><th scope="col">Members</th><th scope="col">Keep running</th><th scope="col">AI key</th><th scope="col">Disk used</th><th scope="col">Disk limit</th></tr></thead>
<tbody>{{range .Rows}}<tr>
<td data-label="Instance"><div><a href="/admin/instances/{{.ID}}">{{.ID}}</a><small>{{.Name}}</small></div></td>
<td data-label="State">{{.State}}</td>
<td data-label="Members"><div>{{range .Members}}<a class="item" href="/admin/people/{{.User}}">{{.User}}</a> {{else}}none{{end}}</div></td>
<td data-label="Keep on">{{if .KeepRunning}}on{{else}}off{{end}}</td>
<td data-label="AI key">{{.Key}}</td>
<td data-label="Disk used">{{.Disk.Use}}</td>
<td data-label="Limit"><div>{{.Disk.Limit}}{{with .Disk.Enforced}}<small>{{.}}</small>{{end}}</div></td>
</tr>{{else}}<tr><td>No instances yet.</td></tr>{{end}}</tbody>
</table>
{{if .Rows}}<p><small>{{.Measured}}</small></p>{{end}}{{end}}

{{define "new-instance"}}{{template "admin"}}
<h1>Create an instance</h1>
{{template "err" .Error}}
<form method="post" action="/admin/instances" class="narrow">
<label>ID <input name="id" value="{{.F.Get "id"}}" required maxlength="30" autocapitalize="none" autocomplete="off" aria-describedby="id-help"></label>
<p id="id-help"><small>a-z, 0-9 and -, at most 30. It becomes part of the address and can't be changed.</small></p>
<label>Name (optional) <input name="name" value="{{.F.Get "name"}}" maxlength="80" autocomplete="off"></label>
<label class="check"><input type="checkbox" name="reuse" value="1"{{if .F.Get "reuse"}} checked{{end}}> Use an old ID again</label>
<p><small>Only needed for the ID of a deleted instance. Its data and backups still exist, and the new members can read them. If it was deleted by command, check the AI keys page: it may still have a key assigned.</small></p>
<button>Create instance</button>
</form>{{end}}

{{define "jobs"}}{{if .Jobs}}<h2>Recent actions</h2>
{{if .Busy}}<p role="status">Still working. <a href="">Check again</a></p>{{end}}
<table>
<thead><tr><th scope="col">Action</th><th scope="col">State</th><th scope="col">Result</th><th scope="col">By, when (UTC)</th></tr></thead>
<tbody>{{range .Jobs}}<tr><td data-label="Action">{{.Action}}</td><td data-label="State">{{.State}}</td><td data-label="Result">{{.Message}}</td><td data-label="By">{{.Actor}}, {{.At}}</td></tr>{{end}}</tbody>
</table>{{end}}{{end}}

{{define "instance"}}{{template "admin"}}
<h1>{{.I.Name}}</h1>
<p>{{.I.ID}} · {{.I.State}} · keep running {{if .I.KeepRunning}}on{{else}}off{{end}}</p>
{{template "done" .Done}}
{{template "jobs" .}}

<h2>Actions</h2>
{{template "err" (index .Err "job")}}
<div class="row">
<form method="post" action="/admin/instances/{{.I.ID}}/stop"><button class="quiet">Stop</button></form>
<form method="post" action="/admin/instances/{{.I.ID}}/backup"><button class="quiet">Back up now</button></form>
<form method="post" action="/admin/instances/{{.I.ID}}/keep-running"><input type="hidden" name="on" value="{{if .I.KeepRunning}}off{{else}}on{{end}}"><button class="quiet">Turn keep running {{if .I.KeepRunning}}off{{else}}on{{end}}</button></form>
</div>
<p><small>A backup stops the instance while it saves. With keep running on, a stopped instance starts again by itself.</small></p>
<p>To restore a backup, run this on the server with the backup's file name:<br><code>docker exec -it agentruntime-edge agentruntime instance restore {{.I.ID}} &lt;file&gt;</code></p>

<h2>Disk</h2>
<p>Used: {{.I.Disk.Use}}{{with .I.Disk.Limit}}<br>Limit: {{.}}{{end}}{{with .I.Disk.Enforced}}, {{.}}{{end}}</p>
<p><small>{{.Measured}}</small></p>

<h2>Members</h2>
{{template "err" (index .Err "member")}}
<table>
<thead><tr><th scope="col">Name</th><th scope="col">Role</th><th scope="col">Action</th></tr></thead>
<tbody>{{range .I.Members}}<tr>
<td data-label="Name"><div><a href="/admin/people/{{.User}}">{{.User}}</a>{{if .Disabled}} <span class="tag">disabled</span>{{end}}</div></td>
<td data-label="Role"><form method="post" action="/admin/instances/{{.Instance}}/members" class="row"><input type="hidden" name="user" value="{{.User}}">
<select name="role" aria-label="Role of {{.User}}"><option value="member">member</option><option value="admin"{{if .Admin}} selected{{end}}>instance admin</option></select><button class="quiet" aria-label="Save role of {{.User}}">Save</button></form></td>
<td data-label="Action"><a href="/admin/instances/{{.Instance}}/members/{{.User}}/remove" aria-label="Remove {{.User}}">Remove…</a></td>
</tr>{{else}}<tr><td>No members.</td></tr>{{end}}</tbody>
</table>
{{if .Others}}<form method="post" action="/admin/instances/{{.I.ID}}/members" class="row">
<label>Add member <select name="user">{{range .Others}}<option value="{{.Name}}">{{.Name}}{{if .Disabled}} (disabled){{end}}</option>{{end}}</select></label>
<label>Role <select name="role"><option value="member">member</option><option value="admin">instance admin</option></select></label>
<button>Add</button>
</form>{{end}}

<h2>AI key</h2>
{{template "err" (index .Err "key")}}
{{if .KeysDown}}<p class="error">The AI keys can't be read right now.</p>{{else}}
<p>Uses: {{.I.Key}}</p>
<form method="post" action="/admin/instances/{{.I.ID}}/key" class="row">
<label>Key <select name="key"><option value="default">default</option><option value="none"{{if eq .I.Key "none"}} selected{{end}}>none (own plan)</option>
{{range .Keys}}{{if ne .Name "none"}}<option value="{{.Name}}"{{if eq .Name $.I.Key}} selected{{end}}>{{.Name}} ({{.Provider}})</option>{{end}}{{end}}</select></label>
<button>Assign</button>
</form>{{end}}

<h2>Name</h2>
{{template "err" (index .Err "rename")}}
<form method="post" action="/admin/instances/{{.I.ID}}/rename" class="row">
<label>Name <input name="name" value="{{.Name}}" required maxlength="80" autocomplete="off"></label>
<button>Rename</button>
</form>

<h2>Delete</h2>
<p><a href="/admin/instances/{{.I.ID}}/delete">Delete {{.I.ID}}…</a></p>{{end}}

{{define "deleted"}}{{template "admin"}}
<h1>{{.ID}} was deleted</h1>
{{template "done" .Done}}
{{template "jobs" .}}
<p>Its data and backups are still on the server.</p>
{{if not .Busy}}<p>If its container is still there, <a href="/admin/instances/{{.ID}}/delete">delete it again</a>.</p>{{end}}{{end}}

{{define "delete"}}{{template "admin"}}
<h1>Delete {{.ID}}?</h1>
<p>The instance, its members and its container are removed. <strong>Its data stays</strong> in the Docker volume <code>ar-v-{{.ID}}</code>, and its backups stay too.</p>
{{template "err" .Error}}
<form method="post" action="/admin/instances/{{.ID}}/delete" class="narrow">
<label>Type {{.ID}} to confirm <input name="confirm" required autocapitalize="none" autocomplete="off"></label>
<button class="danger">Delete</button>
</form>
<p><a href="/admin/instances">Cancel</a></p>{{end}}

{{define "keys"}}{{template "admin"}}
<h1>AI keys</h1>
{{template "done" .Done}}
{{if .KeysDown}}<p class="error" role="alert">The AI keys can't be read right now.</p>{{else}}
<table>
<thead><tr><th scope="col">Key</th><th scope="col">Provider</th><th scope="col">Instances</th></tr></thead>
<tbody>{{range .Listing.Keys}}<tr>
<td data-label="Key">{{.Name}}</td><td data-label="Provider">{{if .Provider}}{{.Provider}}{{else}}own plan{{end}}{{range .Use}}<br><small>{{.}}</small>{{end}}</td>
<td data-label="Instances"><div>{{range .Instances}}{{if index $.Known .}}<a class="item" href="/admin/instances/{{.}}">{{.}}</a> {{else}}<form method="post" action="/admin/keys" class="row"><span>{{.}} (no such instance)</span><input type="hidden" name="instance" value="{{.}}"><input type="hidden" name="key" value="default"><button class="quiet" aria-label="Release the key of {{.}}">Release</button></form>{{end}}{{else}}none{{end}}</div></td>
</tr>{{end}}<tr>
<td data-label="Key">default</td><td data-label="Provider">{{with .Listing.DefaultProvider}}{{.}}{{else}}not set{{end}}</td><td data-label="Instances">all others</td>
</tr></tbody>
</table>
<h2>Assign a key</h2>
{{template "err" .Error}}
<form method="post" action="/admin/keys" class="row">
<label>Instance <select name="instance">{{range .Instances}}<option value="{{.ID}}"{{if eq .ID ($.F.Get "instance")}} selected{{end}}>{{.ID}} ({{.Name}})</option>{{end}}</select></label>
<label>Key <select name="key"><option value="default">default</option><option value="none">none (own plan)</option>
{{range .Listing.Keys}}{{if ne .Name "none"}}<option value="{{.Name}}">{{.Name}} ({{.Provider}})</option>{{end}}{{end}}</select></label>
<button>Assign</button>
</form>{{end}}
<h2>Add or remove keys</h2>
<p>Keys are added by command only, so a real key never passes through this page. On the server:</p>
<p><code>docker exec -it agentruntime-egress agentruntime key add &lt;name&gt;</code></p>
<p>For another provider add <code>--provider opencode-go</code> or <code>--provider anthropic</code>. To delete a key, use <code>key remove &lt;name&gt;</code>.</p>{{end}}

{{define "audit"}}{{template "admin"}}
<h1>Audit log</h1>
<form method="get" action="/admin/audit" role="search" class="row">
<label>Person <input name="person" value="{{.Person}}" list="people" autocapitalize="none"></label>
<label>Instance <input name="instance" value="{{.Instance}}" list="instances" autocapitalize="none"></label>
<button>Filter</button>
<datalist id="people">{{range .Users}}<option value="{{.Name}}">{{end}}</datalist>
<datalist id="instances">{{range .Instances}}<option value="{{.ID}}">{{end}}</datalist>
</form>
{{if or .Person .Instance}}<p><a href="/admin/audit">Show everything</a></p>{{end}}
{{template "log" .Log}}
<p class="row">{{with .Newer}}<a href="{{.}}">Newer</a>{{end}} <span>Page {{.Page}}</span> {{with .Older}}<a href="{{.}}">Older</a>{{end}}</p>{{end}}
`))
