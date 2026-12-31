package edge

import (
	_ "embed"
	"html/template"

	"github.com/faetschi/agentruntime/internal/aikeys"
)

// The parts every page is built from, so a new page looks right without copying markup. TestUI shows them all.
// html/template has no slots, so what goes around other markup is a pair: the part and its end.

//go:embed style.css
var style string

// The policy allows no style attributes and no images but those drawn here.
var pages = template.Must(template.New("").Funcs(partFuncs).Parse(uiParts))

var partFuncs = template.FuncMap{
	"heading":   func(title, lead string) heading { return heading{Title: title, Lead: lead} },
	"lamp":      func(kind, word string) lamp { return lamp{kind, word} },
	"sheet":     func(id, title string) sheet { return sheet{ID: id, Title: title} },
	"empty":     func(title, text string) empty { return empty{Title: title, Text: text} },
	"check":     func(name, text string) check { return check{Name: name, Text: text} },
	"buttons":   func(label, cancel string) buttons { return buttons{Label: label, Cancel: cancel} },
	"keyChoice": func(keys []aikeys.Entry, current string) keyChoice { return keyChoice{keys, current} },
}

// heading is the top of an admin page.
type heading struct {
	Title, Lead string
	Crumbs      []piece // the way back
	Do          piece   // what can be done from here
}

func (h heading) Under(href, text string) heading {
	h.Crumbs = append(h.Crumbs, piece{Text: text, Href: href})
	return h
}

func (h heading) Action(href, text string) heading {
	h.Do = piece{Text: text, Href: href}
	return h
}

// lamp is a state: a lamp and always a word.
type lamp struct{ Kind, Word string }

type sheet struct {
	ID, Title string
	Grave     bool
}

func (s sheet) Danger(grave bool) sheet { s.Grave = grave; return s }

// empty says that there is nothing, and what to do about it.
type empty struct {
	Title, Text string
	First       piece // a link before the text
}

func (e empty) Link(href, text string) empty { e.First = piece{Text: text, Href: href}; return e }

type check struct {
	Name, Text, Help string
	Checked          bool
}

func (c check) On(checked bool) check     { c.Checked = checked; return c }
func (c check) Described(id string) check { c.Help = id; return c }

type buttons struct {
	Label, Cancel string
	Dangerous     bool
}

func (b buttons) Danger() buttons { b.Dangerous = true; return b }

type keyChoice struct {
	Keys    []aikeys.Entry
	Current string
}

const uiParts = `
{{define "head"}}<!doctype html>
<html lang="en">
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<meta name="color-scheme" content="light dark">
<title>{{with .}}{{.}} – {{end}}AgentRuntime</title>
<link rel="stylesheet" href="/_agentruntime/style.css">{{end}}

{{define "brand"}}<p class="brand"><svg class="mark" viewBox="0 0 22 22" aria-hidden="true"><rect x="1" y="1" width="20" height="20" rx="4"/><circle cx="7" cy="7" r="2.6" class="lit"/><circle cx="15" cy="7" r="2.6" class="lit"/><circle cx="7" cy="15" r="2.6" class="lit"/><circle cx="15" cy="15" r="2.6"/></svg>AgentRuntime</p>{{end}}

{{define "gatebody"}}<body class="gate">
<main>
{{template "brand"}}{{end}}

{{define "gate"}}{{template "head" .}}
{{template "gatebody"}}{{end}}

{{define "admin"}}
<body class="admin">
<a class="skip" href="#content">Skip to the content</a>
<header class="rail">
{{template "brand"}}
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

{{define "heading"}}{{with .Crumbs}}<p class="crumb">{{range $n, $c := .}}{{if $n}} {{end}}<a href="{{.Href}}">{{.Text}}</a>{{end}}</p>
{{end}}{{if .Do.Href}}<div class="title"><h1>{{.Title}}</h1> <a class="button" href="{{.Do.Href}}">{{.Do.Text}}</a></div>{{else}}<h1>{{.Title}}</h1>{{end}}{{with .Lead}}
<p class="lead">{{.}}</p>{{end}}{{end}}

{{define "lamp"}}<span class="state {{.Kind}}">{{.Word}}</span>{{end}}
{{define "state"}}<span class="state {{.}}">{{if eq . "running"}}Running{{else if eq . "stopped"}}Stopped{{else}}State unknown{{end}}</span>{{end}}
{{define "tag"}}<span class="tag">{{.}}</span>{{end}}
{{define "bar"}}<svg class="bar{{if .Over}} over{{end}}" aria-hidden="true"><rect width="{{.Percent}}%" height="100%"/></svg>{{end}}

{{define "done"}}{{with .}}<p class="done" role="status">{{.}}</p>{{end}}{{end}}
{{define "err"}}{{with .}}<p class="error">{{.}}</p>{{end}}{{end}}
{{define "alert"}}{{with .}}<p class="error" role="alert">{{.}}</p>{{end}}{{end}}
{{define "errs"}}{{range $at, $message := .}}<p class="error" role="alert"><strong>That did not work.</strong> {{$message}} <a href="#{{$at}}">Go to the form</a></p>{{end}}{{end}}
{{define "warnings"}}{{with .}}<div class="warn" role="alert"><strong>Careful:</strong>{{range .}}<p>{{.}}</p>{{end}}</div>{{end}}{{end}}
{{define "failed"}}{{range .}}<div class="error"><strong>The last {{.Action}} started here failed, {{.Ago}}.</strong> {{.Message}}</div>{{end}}{{end}}
{{define "working"}}{{if .Busy}}<p class="working" role="status"><span class="state busy">Still working.</span> {{with index .Jobs 0}}The {{.Action}} was started by {{.Actor}}, {{.Ago}}.{{end}} <a href="">Check again</a></p>{{end}}{{end}}

{{define "piece"}}{{if .Href}}<a href="{{.Href}}">{{.Text}}</a>{{else}}{{.Text}}{{with .Tag}} {{template "tag" .}}{{end}}{{end}}{{end}}
{{define "what"}}{{range .}}{{template "piece" .}}{{end}}{{end}}

{{define "tiles"}}<dl class="facts">{{end}}
{{define "tilesEnd"}}</dl>{{end}}
{{define "after"}}<dl class="after">{{end}}
{{define "afterEnd"}}</dl>{{end}}

{{define "sheet"}}<section class="sheet{{if .Grave}} grave{{end}}"{{with .ID}} id="{{.}}"{{end}}>
<div><h2>{{.Title}}</h2>{{end}}
{{define "sheetBody"}}</div>
<div>{{end}}
{{define "sheetEnd"}}</div>
</section>{{end}}

{{define "empty"}}<p class="empty"><strong>{{.Title}}</strong> {{if .First.Href}}<a href="{{.First.Href}}">{{.First.Text}}</a> {{end}}{{.Text}}</p>{{end}}

{{define "check"}}<label class="check"><input type="checkbox" name="{{.Name}}" value="1"{{if .Checked}} checked{{end}}{{with .Help}} aria-describedby="{{.}}"{{end}}> {{.Text}}</label>{{end}}
{{define "roles"}}<option value="member">member</option><option value="admin">instance admin</option>{{end}}
{{define "keyoptions"}}<option value="default">default</option><option value="none"{{if eq .Current "none"}} selected{{end}}>none (own plan)</option>
{{range .Keys}}{{if ne .Name "none"}}<option value="{{.Name}}"{{if eq .Name $.Current}} selected{{end}}>{{.Name}} ({{.Provider}})</option>{{end}}{{end}}{{end}}

{{define "buttons"}}<p class="buttons"><button{{if .Dangerous}} class="danger"{{end}}>{{.Label}}</button> <a href="{{.Cancel}}">Cancel</a></p>{{end}}

{{define "confirm"}}<form method="post" action="{{.}}" class="plate narrow">{{end}}
{{define "confirmEnd"}}{{template "buttons" .Danger}}
</form>{{end}}

{{define "jobs"}}{{if .Jobs}}<section class="sheet">
<div><h2>Recent actions</h2><p>What was started from these pages. It goes on if you close the browser.</p></div>
<table>
<thead><tr><th scope="col">Action</th><th scope="col">State</th><th scope="col">Result</th><th scope="col">By, when (UTC)</th></tr></thead>
<tbody>{{range .Jobs}}<tr><td data-label="Action">{{.Action}}</td><td data-label="State"><span class="state {{if eq .State "failed"}}failed{{else if eq .State "done"}}ok{{else}}busy{{end}}">{{.State}}</span></td><td data-label="Result">{{.Message}}</td><td data-label="By"><div>{{.Actor}}<small>{{.At}}</small></div></td></tr>
{{end}}</tbody>
</table>
</section>{{end}}{{end}}
`
