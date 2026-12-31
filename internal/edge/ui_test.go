package edge

import (
	"html/template"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"text/template/parse"

	"github.com/faetschi/agentruntime/internal/aikeys"
	"github.com/faetschi/agentruntime/internal/store"
)

// Every part in all its states. PARTS_OUT=<dir> writes it there to look at in a browser.
const sample = `
{{define "sample"}}{{template "head" "Parts"}}{{template "admin" .}}
{{template "heading" (((heading "Every part").Under "#" "Back").Action "plus" "#" "Do it")}}
<div class="head"><div>{{template "rename" (rename "#" "name" "Name" "Changed in place" "")}}</div>
<div class="do"><form class="auto" data-auto><label class="switch"><input type="checkbox" role="switch" checked>On</label><label class="switch"><input type="checkbox" role="switch">Off</label><button class="quiet nojs">Save</button>{{template "sign"}}</form>
<a class="button quiet" href="#">{{icon "history"}}Quiet</a><a class="button stop" href="#">{{icon "square"}}Stop</a>{{template "menu" ((((menu "this").Item "pencil" "#" "Edit").Asks "square" "#" "Stop").Grave "trash-2" "#" "Delete")}}</div></div>
{{template "done" "Saved."}}{{template "err" "That is wrong."}}{{template "errs" .Errs}}{{template "failed" .Failed}}
<div class="cols"><div class="stack">
{{template "panel" (((panel "one" "A panel").Of 3).Help "it" "What it is, on request.")}}
<ul class="healths">{{range .Lamps}}<li>{{.}}{{template "lamp" (lamp . "A word")}}</li>{{end}}</ul>
<p>{{template "state" "running"}} {{template "state" "stopped"}} {{template "state" "unknown"}}</p>
<p>{{template "what" .What}}</p>
<form class="add">{{template "finder" (finder "q" "Find a person" "")}}{{template "role" (role "Role" true)}}<button>{{icon "plus"}}Add</button></form>
<form class="auto" data-auto>{{template "role" (role "Role" false)}}{{template "sign"}}</form>
<form class="auto" data-auto>{{template "key" (keyChoice .Keys "none")}}{{template "sign"}}</form>
{{template "panelEnd"}}
{{template "jobs" .}}
{{template "empty" ((empty "box" "Nothing here yet" "What to do about it.").Link "#" "Do this")}}
</div><div class="stack">
{{template "panel" (panel "two" "Meters")}}<div class="meters">{{template "meter" (meter "Some" .Bar "10 GB")}}{{template "meter" (meter "Nearly full" .Near "10 GB")}}{{template "meter" (meter "Too much" .Full "10 GB")}}{{template "meter" (meter "No limit" .Bar "")}}
{{range .Budgets}}{{template "budget" .}}{{end}}</div>{{template "panelEnd"}}
</div></div>
<form class="plate form" data-checked>
{{template "field" ((field "a" "A field" "Its rule, before the mistake").Is "typed")}}
{{template "field" (((field "b" "A field with a mistake" "Its rule").Is "Typed").Wrong "What is wrong with it.")}}
{{template "field" ((((((field "c" "With all" "Its rule").End ".example").From "x").NotNeeded).For "a").Checked "id")}}
{{template "field" (((field "d" "Password" "At least 12 characters").Secret "new-password").Between 12 72)}}
{{template "field" (((field "e" "Again" "The same again").Secret "new-password").SameAs "d")}}
{{template "buttons" (buttons "plus" "Create" "#")}}
</form>
{{template "ask" (ask "#" "Really?")}}
<ul>{{template "warnings" .Warnings}}{{template "ends" "What ends"}}{{template "again" "What starts again"}}{{template "stays" "What stays"}}</ul>
{{template "check" (check "f" "Not ticked")}}{{template "check" (((check "g" "Ticked").On true).Why "Why one would.")}}
{{template "buttons" ((buttons "trash-2" "Delete" "#").Danger)}}{{template "buttons" ((buttons "square" "Stop" "#").Stop)}}
</form>{{end}}
{{define "sample-gate"}}{{template "gate" "Parts"}}
<h1>One thing in the middle</h1>{{end}}`

func TestUI(t *testing.T) {
	set := template.Must(template.Must(template.New("").Funcs(partFuncs).Parse(uiParts)).Parse(sample))
	css := func(where, html string) {
		for _, m := range regexp.MustCompile(`class="([^"]*)"`).FindAllStringSubmatch(html, -1) {
			if strings.HasPrefix(m[1], "i ") { // an icon and its name
				continue
			}
			for _, class := range strings.Fields(m[1]) {
				if !regexp.MustCompile(`\.` + regexp.QuoteMeta(class) + `([^\w-]|$)`).MatchString(style + script) {
					t.Errorf("%s: class %q is not in style.css or admin.js", where, class)
				}
			}
		}
	}

	job := struct {
		store.Job
		Ago string
	}{store.Job{Action: "backup", Actor: "ann", State: store.JobFailed, Message: "No space."}, "1 h ago"}
	jobs := []any{job, job, job}
	for n, state := range []string{store.JobFailed, store.JobDone, store.JobRunning} {
		j := job
		j.State = state
		jobs[n] = j
	}
	d := data{"Section": "", "Me": store.User{Display: "Ann"}, "Errs": map[string]string{"one": "Wrong."},
		"Warnings": []string{"Nobody else can open it."}, "Busy": true, "Jobs": jobs, "Failed": jobs[:1],
		"Lamps": []string{"running", "enabled", "warn", "failed", "busy", "ok", "stopped", "disabled", "unknown"},
		"Bar":   size{Text: "4.0 GB", Percent: 40}, "Near": size{Text: "9.4 GB", Percent: 94}, "Full": size{Text: "11.0 GB", Percent: 100, Over: true},
		"Budgets": []budget{{Unknown: true}, {}, {Limit: "$100", Spent: "$62.40", Share: size{Percent: 62}, Resets: "Starts again on 1 Feb", Partial: true}, {Limit: "$80", Spent: "$79", Share: size{Percent: 98}}, {Limit: "$80", Spent: "$81", Share: size{Percent: 100, Over: true}}},
		"What":    []piece{{Text: "A link", Href: "#"}, {Text: " and "}, {Text: "AgentRuntime", Tag: "system"}}, "Keys": []aikeys.Entry{{Name: "team", Provider: "anthropic"}}}
	for file, name := range map[string]string{"sample.html": "sample", "gate.html": "sample-gate"} {
		var b strings.Builder
		if err := set.ExecuteTemplate(&b, name, d); err != nil {
			t.Fatal(err)
		}
		css(file, b.String())
		if dir := os.Getenv("PARTS_OUT"); dir != "" {
			page := strings.NewReplacer(stylePath, "style.css", scriptPath, "admin.js").Replace(b.String())
			if err := os.WriteFile(filepath.Join(dir, file), []byte(page), 0o600); err != nil {
				t.Fatal(err)
			}
			for file, text := range map[string]string{"style.css": style, "admin.js": script} {
				if err := os.WriteFile(filepath.Join(dir, file), []byte(text), 0o600); err != nil {
					t.Fatal(err)
				}
			}
		}
	}

	var used []string
	var reach func(name string)
	reach = func(name string) {
		walk(set.Lookup(name).Tree.Root, func(n parse.Node) {
			if c, ok := n.(*parse.TemplateNode); ok && !slices.Contains(used, c.Name) {
				used = append(used, c.Name)
				reach(c.Name)
			}
		})
	}
	reach("sample")
	reach("sample-gate")

	// The pages. What one of them does around the parts on purpose, once, is listed here.
	once := map[string]string{"list": `<li class="empty">`, "enter": `<script nonce="`,
		"key-form": `<div class="field">`, "delete-key": `<li class="ends">`, "person": `<p class="buttons">`}
	own := regexp.MustCompile(`class="([^"]* )?(state|sign|done|error|bar|meter|info|menu|empty|find|check|buttons|brand|mark|crumb|rename|rail|skip|me|ends|stays|ask|field|box|rule)[ "]`)
	parts := template.Must(template.New("").Funcs(partFuncs).Parse(uiParts))
	// Every icon there is must be used, and icon panics for one there isn't.
	all := ""
	files, _ := filepath.Glob("*.go")
	// A page file that defines a part again would replace it everywhere.
	for _, file := range files {
		src, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		if file != "icons.go" && !strings.HasSuffix(file, "_test.go") {
			all += string(src)
		}
		for _, m := range regexp.MustCompile(`{{-?\s*(?:define|block)\s+"([^"]+)"`).FindAllStringSubmatch(string(src), -1) {
			if file != "ui.go" && !strings.HasSuffix(file, "_test.go") && parts.Lookup(m[1]) != nil {
				t.Errorf("%s: %q is a part's name", file, m[1])
			}
		}
	}
	for name := range icons {
		if !strings.Contains(all, `"`+name+`"`) {
			t.Errorf("icon %q is not used", name)
		}
	}
	for _, page := range pages.Templates() {
		name := page.Name()
		if parts.Lookup(name) != nil {
			if name != "" && !slices.Contains(used, name) {
				t.Errorf("part %q is not on the sample page", name)
			}
			continue
		}
		if page.Tree == nil {
			continue
		}
		var b strings.Builder
		walk(page.Tree.Root, func(n parse.Node) {
			if text, ok := n.(*parse.TextNode); ok {
				b.Write(text.Text)
				b.WriteByte(' ')
			}
		})
		css(name, b.String())
		html := strings.Replace(b.String(), once[name], "", 1)
		for _, bad := range []string{"style=", "<script", "<svg"} {
			if strings.Contains(html, bad) {
				t.Errorf("%s: %s belongs in ui.go, if anywhere", name, bad)
			}
		}
		if m := own.FindString(html); m != "" {
			t.Errorf("%s: %s is a part's class, use the part", name, m)
		}
		for _, td := range regexp.MustCompile(`<td[^>]*>`).FindAllString(html, -1) {
			if !strings.Contains(td, "data-label=") && !strings.Contains(td, `class="act"`) {
				t.Errorf("%s: %s needs data-label, which names it on a phone", name, td)
			}
		}
	}
}

// walk calls f for every node below n.
func walk(n parse.Node, f func(parse.Node)) {
	f(n)
	var b *parse.BranchNode
	switch n := n.(type) {
	case *parse.ListNode:
		for _, c := range n.Nodes {
			walk(c, f)
		}
	case *parse.IfNode:
		b = &n.BranchNode
	case *parse.RangeNode:
		b = &n.BranchNode
	case *parse.WithNode:
		b = &n.BranchNode
	}
	if b != nil {
		walk(b.List, f)
		if b.ElseList != nil {
			walk(b.ElseList, f)
		}
	}
}
