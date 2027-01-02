package edge

import (
	_ "embed"
	"html/template"
	"strconv"

	"github.com/faetschi/agentruntime/internal/aikeys"
)

// The parts every page is built from, so a new page looks right without copying markup. TestUI shows them all.
// html/template has no slots, so what goes around other markup is a pair: the part and its end.

//go:embed style.css
var style string

// script makes the admin pages quicker to use. Every form works without it.
//
//go:embed admin.js
var script string

// The policy allows no style attributes and no images but those drawn here.
var pages = template.Must(template.New("").Funcs(partFuncs).Parse(uiParts))

var partFuncs = template.FuncMap{
	"icon":      icon,
	"heading":   func(title string) heading { return heading{Title: title} },
	"lamp":      func(kind, word string) lamp { return lamp{kind, word} },
	"panel":     func(id, title string) panel { return panel{ID: id, Title: title} },
	"info":      func(about, text string) info { return info{About: about, Text: text} },
	"menu":      func(about string) menu { return menu{About: about} },
	"empty":     func(icon, title, text string) empty { return empty{Icon: icon, Title: title, Text: text} },
	"field":     func(name, label, rule string) field { return field{Name: name, Label: label, Rule: rule, Type: "text"} },
	"finder":    func(name, label, list string) finder { return finder{Name: name, Label: label, List: list} },
	"role":      func(whose string, admin bool) role { return role{whose, admin} },
	"check":     func(name, text string) check { return check{Name: name, Text: text} },
	"ask":       func(action, title string) question { return question{Action: action, Title: title} },
	"buttons":   func(icon, label, cancel string) buttons { return buttons{Icon: icon, Label: label, Cancel: cancel} },
	"keyChoice": func(keys []aikeys.Entry, current string) keyChoice { return keyChoice{keys, current} },
	"budgets":   budgetsOf,
	"rate":      rate,
	"ago":       agoMoment,
	"lasting":   lasting,
	"clock":     clock,
	"day":       day,
	"ended":     ended,
	"switch":    func(action, label string, on bool) toggle { return toggle{Action: action, Label: label, On: on} },
	"to":        func(href, text string) piece { return piece{Text: text, Href: href} },
	"meter":     func(label string, of size, limit string) meter { return meter{label, of, limit} },
	"rename": func(action, name, label, now, typed string) rename {
		return rename{action, name, label, now, typed}
	},
}

// heading is the top of an admin page without actions of its own.
type heading struct {
	Title    string
	Back, Do piece // the way back, and the one thing to do from here
	Icon     string
}

func (h heading) Under(href, text string) heading { h.Back = piece{Text: text, Href: href}; return h }

func (h heading) Action(icon, href, text string) heading {
	h.Do, h.Icon = piece{Text: text, Href: href}, icon
	return h
}

// lamp is a state: a lamp or an icon, and always a word.
type lamp struct{ Kind, Word string }

type panel struct {
	ID, Title string
	Count     string
	Info      info
}

func (p panel) Of(n int) panel                { p.Count = strconv.Itoa(n); return p }
func (p panel) Help(about, text string) panel { p.Info = info{About: about, Text: text}; return p }
func (p panel) Guide(href string) panel       { p.Info.Guide = href; return p }

// info is an explanation that opens on request.
type info struct{ About, Text, Guide string } // Guide is the address of the guide that says how

// menu holds the actions that are not needed every day.
type menu struct {
	About string
	Items []menuItem
}

type menuItem struct {
	Icon, Text, Href string
	Ask, Grave       bool
}

func (m menu) Item(icon, href, text string) menu {
	m.Items = append(m.Items, menuItem{Icon: icon, Text: text, Href: href})
	return m
}

// Asks is an Item that leads to a question.
func (m menu) Asks(icon, href, text string) menu {
	m.Items = append(m.Items, menuItem{Icon: icon, Text: text, Href: href, Ask: true})
	return m
}

// Grave is one that ends or deletes something.
func (m menu) Grave(icon, href, text string) menu {
	m.Items = append(m.Items, menuItem{Icon: icon, Text: text, Href: href, Ask: true, Grave: true})
	return m
}

// empty says that there is nothing, and what to do about it.
type empty struct {
	Icon, Title, Text string
	First             piece
}

func (e empty) Link(href, text string) empty { e.First = piece{Text: text, Href: href}; return e }

// field is one input with its rule, which becomes the message when something is wrong. Check is what the script asks
// the server about it, see check.
type field struct {
	Name, Label, Rule, Type string
	Value, Error            string
	Check, Fills, Same      string
	Complete, Suffix, List  string
	Min, Max                int // characters at least, bytes at most
	Optional                bool
}

func (f field) Is(value string) field      { f.Value = value; return f }
func (f field) Wrong(message string) field { f.Error = message; return f }
func (f field) Checked(kind string) field  { f.Check = kind; return f }
func (f field) For(fills string) field     { f.Fills = fills; return f } // the field a suggestion goes into
func (f field) End(suffix string) field    { f.Suffix = suffix; return f }
func (f field) From(list string) field     { f.List = list; return f }
func (f field) NotNeeded() field           { f.Optional = true; return f }
func (f field) SameAs(name string) field   { f.Same = name; return f }
func (f field) Between(min, max int) field { f.Min, f.Max = min, max; return f }
func (f field) Secret(auto string) field   { f.Type, f.Complete = "password", auto; return f }

// rename is a title that can be changed in place. Now is the name it has, and Typed what someone tried instead.
type rename struct{ Action, Field, Label, Now, Typed string }

// toggle is a switch that saves itself.
type toggle struct {
	Action, Label string
	On            bool
	Info          info
}

func (t toggle) Help(text string) toggle { t.Info = info{About: t.Label, Text: text}; return t }

// meter is how much there is of a limit, if there is one.
type meter struct {
	Label string
	Of    size
	Limit string
}

// finder is a search in a list the page has.
type finder struct {
	Name, Label, List, Value string
	Required                 bool
}

func (f finder) Is(value string) finder { f.Value = value; return f }
func (f finder) Needed() finder         { f.Required = true; return f }

type role struct {
	Whose string
	Admin bool
}

type check struct {
	Name, Text, Help string
	Checked          bool
}

func (c check) On(checked bool) check { c.Checked = checked; return c }
func (c check) Why(help string) check { c.Help = help; return c }

// question is asked before something ends. The script shows it over the page it was asked on.
type question struct{ Action, Title string }

type buttons struct {
	Icon, Label, Cancel string
	Kind                string
}

func (b buttons) Danger() buttons { b.Kind = "danger"; return b }
func (b buttons) Stop() buttons   { b.Kind = "stop"; return b }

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
<script src="/_agentruntime/admin.js"></script>
<body class="admin">
<a class="skip" href="#content">Skip to the content</a>
<header class="rail">
{{template "brand"}}
<nav aria-label="Admin">
<a href="/admin"{{if eq .Section ""}} aria-current="page"{{end}}>{{icon "layout-dashboard"}}Overview</a>
<a href="/admin/people"{{if or (eq .Section "people") (eq .Section "new-person")}} aria-current="page"{{end}}>{{icon "users"}}People</a>
<a href="/admin/instances"{{if or (eq .Section "instances") (eq .Section "new-instance")}} aria-current="page"{{end}}>{{icon "box"}}Instances</a>
<a href="/admin/keys"{{if or (eq .Section "keys") (eq .Section "new-key")}} aria-current="page"{{end}}>{{icon "key-round"}}AI keys</a>
<a href="/admin/audit"{{if eq .Section "audit"}} aria-current="page"{{end}}>{{icon "scroll-text"}}Audit log</a>
</nav>
<p class="notice" role="status"></p>
<div class="me"><strong>{{.Me.Display}}</strong><a href="/" title="My instances">{{icon "grid-2x2"}}<span>My instances</span></a><a href="/admin/help" title="Help">{{icon "circle-help"}}<span>Help</span></a>
<form method="post" action="/logout"><button title="Log out">{{icon "log-out"}}<span>Log out</span></button></form></div>
</header>
<template id="sign-saving">{{icon "loader-circle"}}</template><template id="sign-saved">{{icon "check"}}</template><template id="sign-failed">{{icon "circle-alert"}}</template>
<main id="content"{{if .Live}} data-live{{end}}>{{end}}

{{define "back"}}<p class="crumb"><a href="{{.Href}}">{{icon "arrow-left"}}{{.Text}}</a></p>{{end}}
{{define "heading"}}<div class="head"><div>{{if .Back.Href}}{{template "back" .Back}}{{end}}<h1>{{.Title}}</h1></div>{{if .Do.Href}}<div class="do"><a class="button" href="{{.Do.Href}}">{{icon .Icon}}{{.Do.Text}}</a></div>{{end}}</div>{{end}}
{{define "rename"}}<form method="post" action="{{.Action}}" class="rename" id="rename" autocomplete="off" data-auto="text"><h1 class="hidden">{{.Now}}</h1>
<label title="{{.Label}}"><span class="hidden">{{.Label}}</span><textarea name="{{.Field}}" rows="1" spellcheck="false" data-was="{{.Now}}">{{or .Typed .Now}}</textarea>{{icon "pencil"}}</label><button class="quiet nojs">Rename</button>{{template "sign"}}</form>{{end}}

{{define "lamp"}}<span class="state {{.Kind}}">{{if eq .Kind "failed"}}{{icon "circle-alert"}}{{else if eq .Kind "warn"}}{{icon "triangle-alert"}}{{else if eq .Kind "ok"}}{{icon "check"}}{{else if eq .Kind "busy"}}{{icon "loader-circle"}}{{end}}{{.Word}}</span>{{end}}
{{define "state"}}<span class="state {{.}}">{{if eq . "running"}}Running{{else if eq . "stopped"}}Stopped{{else}}State unknown{{end}}</span>{{end}}
{{define "time"}}<time datetime="{{.At}}" title="{{.UTC}}"{{with .Show}} data-show="{{.}}"{{end}}>{{.Text}}</time>{{end}}
{{define "switch"}}<form method="post" action="{{.Action}}" class="auto" autocomplete="off" data-auto><label class="switch"><input type="checkbox" role="switch" name="on" value="on"{{if .On}} checked{{end}}>{{.Label}}</label><input type="hidden" name="on" value="off">{{template "info" .Info}}<button class="quiet nojs">Save</button>{{template "sign"}}</form>{{end}}
{{define "sign"}}<span class="sign" role="status"></span>{{end}}
{{define "bar"}}<svg class="bar{{if .Over}} over{{else if .Near}} near{{end}}" aria-hidden="true"><rect width="{{.Percent}}%" height="100%"/></svg>{{end}}
{{define "meter"}}<div class="meter"><p><span>{{.Label}}</span><span class="num"><strong>{{.Of.Text}}</strong>{{with .Limit}} of {{.}}{{end}}</span></p>{{if .Limit}}{{template "bar" .Of}}{{end}}</div>{{end}}
{{define "budget"}}<div class="meter">{{if .Unknown}}<p class="hint">Not known right now</p>{{else if not .Limit}}<p class="hint">No budget</p>{{else}}<p><span class="num"><strong>{{.Spent}}</strong> of {{.Limit}}</span>{{if .Share.Over}}{{template "lamp" (lamp "failed" .Word)}}{{else if .Share.Near}}{{template "lamp" (lamp "warn" .Word)}}{{else}}{{template "resets" .}}{{end}}</p>{{template "bar" .Share}}{{if or .Share.Over .Share.Near}}{{template "resets" .}}{{end}}{{if .Partial}}<small>For some of its models only</small>{{end}}{{with .Note}}<small class="warn">{{icon "triangle-alert"}}{{.}}</small>{{end}}{{end}}</div>{{end}}

{{define "resets"}}{{if .Resets}}<small>Starts again {{if .Expected}}about{{else}}on{{end}} {{template "time" (day .Resets)}}</small>{{end}}{{end}}

{{define "done"}}{{with .}}<p class="done{{if lt (len .) 60}} short{{end}}" role="status">{{icon "check"}}<span>{{.}}</span></p>{{end}}{{end}}
{{define "err"}}{{with .}}<p class="error" role="alert">{{icon "circle-alert"}}<span>{{.}}</span></p>{{end}}{{end}}
{{define "errs"}}{{range $at, $message := .}}<p class="error" role="alert">{{icon "circle-alert"}}<span><strong>That did not work.</strong> {{$message}}</span></p>{{end}}{{end}}
{{define "warnings"}}{{range .}}<li class="ends">{{icon "triangle-alert"}}<strong>{{.}}</strong></li>{{end}}{{end}}
{{define "failed"}}{{range .}}<div class="error">{{icon "circle-alert"}}<span><strong>The last {{.Action}} failed, {{template "time" (ago .At)}}.</strong> {{.Message}}</span></div>{{end}}{{end}}

{{define "piece"}}{{if .Href}}<a href="{{.Href}}">{{.Text}}</a>{{else}}{{.Text}}{{with .Tag}} <span class="tag">{{.}}</span>{{end}}{{end}}{{end}}
{{define "what"}}{{range .}}{{template "piece" .}}{{end}}{{end}}

{{define "info"}}<details class="info"><summary aria-label="About {{.About}}">{{icon "info"}}</summary><p class="pop">{{.Text}}{{with .Guide}} <a href="{{.}}" rel="noreferrer">The guide says how</a>{{end}}</p></details>{{end}}
{{define "menu"}}<details class="menu"><summary aria-label="More for {{.About}}" title="More">{{icon "ellipsis"}}</summary><div class="pop">{{range .Items}}<a href="{{.Href}}"{{if .Grave}} class="grave"{{end}}{{if .Ask}} data-ask{{end}}>{{icon .Icon}}{{.Text}}</a>{{end}}</div></details>{{end}}

{{define "panel"}}<section class="plate"{{with .ID}} id="{{.}}"{{end}}><h2>{{.Title}}{{with .Count}} <span class="count">{{.}}</span>{{end}}{{with .Info.Text}} {{template "info" $.Info}}{{end}}</h2>{{end}}
{{define "panelEnd"}}</section>{{end}}

{{define "empty"}}<p class="empty">{{icon .Icon}}<strong>{{.Title}}</strong>{{with .Text}}<span>{{.}}</span>{{end}}{{if .First.Href}}<a class="button" href="{{.First.Href}}">{{.First.Text}}</a>{{end}}</p>{{end}}

{{define "field"}}<div class="field{{if .Error}} wrong{{end}}"><label for="f-{{.Name}}">{{.Label}}</label>
<span class="box"><input id="f-{{.Name}}" name="{{.Name}}" type="{{.Type}}" value="{{.Value}}" aria-describedby="r-{{.Name}}" autocapitalize="{{if or (eq .Check "name") (eq .Check "display")}}words{{else}}none{{end}}" spellcheck="false" autocomplete="{{or .Complete "off"}}"{{if not .Optional}} required{{end}}{{if .Error}} aria-invalid="true"{{end}}{{with .Check}} data-check="{{.}}"{{end}}{{with .Fills}} data-fills="{{.}}"{{end}}{{with .Same}} data-same="{{.}}"{{end}}{{with .Min}} data-min="{{.}}"{{end}}{{with .Max}} data-max="{{.}}"{{end}}{{with .List}} list="{{.}}"{{end}}>{{with .Suffix}}<span class="suffix">{{.}}</span>{{end}}<span class="mark-good">{{icon "circle-check"}}</span><span class="mark-wrong">{{icon "circle-alert"}}</span></span>
<p class="rule" id="r-{{.Name}}" aria-live="polite" data-rule="{{.Rule}}">{{or .Error .Rule}}</p></div>{{end}}
{{define "finder"}}<span class="find">{{icon "search"}}<input aria-label="{{.Label}}" {{if .List}}list="{{.List}}"{{else}}type="search"{{end}}{{if .Required}} required{{end}} name="{{.Name}}" value="{{.Value}}" placeholder="{{.Label}}" autocomplete="off" autocapitalize="none"></span>{{end}}
{{define "role"}}<span class="pick">{{icon "user"}}{{icon "shield"}}<select name="role" aria-label="{{.Whose}}"><option value="member">User</option><option value="admin"{{if .Admin}} selected{{end}}>Admin</option></select>{{icon "chevron-down"}}</span>{{end}}
{{define "key"}}<span class="pick">{{icon "key-round"}}<select name="key" aria-label="AI key"><option value="default" data-note="shared">default</option>
{{range .Keys}}{{if ne .Name "none"}}<option value="{{.Name}}"{{if eq .Name $.Current}} selected{{end}} data-note="{{.Provider}}">{{.Name}}</option>{{end}}{{end}}<option value="none"{{if eq .Current "none"}} selected{{end}} data-note="own plan">none</option></select>{{icon "chevron-down"}}</span>{{end}}
{{define "check"}}<label class="check"><input type="checkbox" name="{{.Name}}" value="1"{{if .Checked}} checked{{end}}><span>{{.Text}}{{with .Help}}<small>{{.}}</small>{{end}}</span></label>{{end}}
{{define "buttons"}}<p class="buttons"><button{{with .Kind}} class="{{.}}"{{end}}>{{icon .Icon}}{{.Label}}</button><a class="button quiet cancel" href="{{.Cancel}}">Cancel</a></p>{{end}}

{{define "ask"}}<form method="post" action="{{.Action}}" class="ask" autocomplete="off"><h1>{{.Title}}</h1>{{end}}
{{define "ends"}}<li class="ends">{{icon "x"}}<span>{{.}}</span></li>{{end}}
{{define "again"}}<li>{{icon "rotate-ccw"}}<span>{{.}}</span></li>{{end}}
{{define "stays"}}<li class="stays">{{icon "check"}}<span>{{.}}</span></li>{{end}}

{{define "jobs"}}{{if .Jobs}}{{template "panel" (panel "jobs" "Recent actions")}}
<table><tbody>{{range .Jobs}}<tr id="job-{{.ID}}" data-ended="{{ended .}}"><td class="name" data-label="Action">{{.Action}}</td><td data-label="State">{{if eq .State "failed" "retrying"}}{{template "lamp" (lamp "failed" "Failed")}}{{else if eq .State "done"}}{{template "lamp" (lamp "ok" "Done")}}{{else if eq .State "waiting"}}{{template "lamp" (lamp "busy" "Waiting")}}{{else}}{{template "lamp" (lamp "busy" "Working")}}{{end}}</td><td data-label="Result"><small>{{.Message}}</small></td><td data-label="By"><small>{{.Actor}}, {{template "time" (ago .At)}}</small></td></tr>
{{end}}</tbody></table>{{template "panelEnd"}}{{end}}{{end}}
`
