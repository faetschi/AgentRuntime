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
{{template "heading" (((heading "Every part" "What a page is built from.").Under "#" "Back").Under "#" "Further").Action "#" "Do it"}}
{{template "heading" (heading "Without anything else" "")}}
{{template "done" "Saved."}}{{template "err" "That is wrong."}}{{template "alert" "That is wrong, read out."}}{{template "errs" .Errs}}
{{template "warnings" .Warnings}}{{template "working" .}}{{template "failed" .Failed}}
<dl class="facts">
<div><dt>Lamps</dt><dd>{{template "state" "running"}} {{template "state" "stopped"}} {{template "state" "unknown"}}</dd></div>
<div><dt>More lamps</dt><dd>{{range .Lamps}}{{template "lamp" (lamp . .)}} {{end}}</dd></div>
<div><dt>Bars</dt><dd>{{template "bar" .Bar}}{{template "bar" .Full}}</dd></div>
<div><dt>Words</dt><dd>{{template "what" .What}} {{template "tag" "tag"}}</dd></div>
</dl>
{{template "sheet" (sheet "one" "A sheet")}}<p>What it is, on the left.</p>{{template "sheetBody"}}
{{template "empty" (empty "Nothing here." "What to do about it.")}}
{{template "empty" ((empty "Nothing yet." "first.").Link "#" "Do this")}}
<form class="row"><label>Role <select>{{template "roles"}}</select></label><label>Key <select>{{template "keyoptions" (keyChoice .Keys "none")}}</select></label></form>
{{template "check" (check "a" "Not ticked")}}{{template "check" (((check "b" "Ticked").On true).Described "one")}}
{{template "buttons" (buttons "Create" "#")}}
{{template "sheetEnd"}}
{{template "jobs" .}}
{{template "sheet" ((sheet "" "A dangerous sheet").Danger true)}}{{template "sheetBody"}}
<form method="post" action="#" class="plate narrow">
<dl class="after"><div><dt>Ends</dt><dd>What ends.</dd></div></dl>
{{template "buttons" ((buttons "Delete" "#").Danger)}}
</form>
{{template "sheetEnd"}}{{end}}
{{define "sample-gate"}}{{template "gate" "Parts"}}
<h1>One thing in the middle</h1>{{end}}`

func TestUI(t *testing.T) {
	set := template.Must(template.Must(template.New("").Funcs(partFuncs).Parse(uiParts)).Parse(sample))
	css := func(where, html string) {
		for _, m := range regexp.MustCompile(`class="([^"]*)"`).FindAllStringSubmatch(html, -1) {
			for _, class := range strings.Fields(m[1]) {
				if !regexp.MustCompile(`\.` + regexp.QuoteMeta(class) + `([^\w-]|$)`).MatchString(style) {
					t.Errorf("%s: class %q is not in style.css", where, class)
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
		"Lamps": []string{"enabled", "disabled", "ok", "failed", "busy"}, "Bar": size{Percent: 40}, "Full": size{Percent: 100, Over: true},
		"What": []piece{{Text: "A link", Href: "#"}, {Text: " and "}, {Text: "AgentRuntime", Tag: "system"}}, "Keys": []aikeys.Entry{{Name: "team", Provider: "anthropic"}}}
	for file, name := range map[string]string{"sample.html": "sample", "gate.html": "sample-gate"} {
		var b strings.Builder
		if err := set.ExecuteTemplate(&b, name, d); err != nil {
			t.Fatal(err)
		}
		css(file, b.String())
		if dir := os.Getenv("PARTS_OUT"); dir != "" {
			page := strings.ReplaceAll(b.String(), stylePath, "style.css")
			if err := os.WriteFile(filepath.Join(dir, file), []byte(page), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, "style.css"), []byte(style), 0o600); err != nil {
				t.Fatal(err)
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
	once := map[string]string{"overview": `<h2 class="state running">`, "new-person": `<p class="warn">`,
		"keys": `<p class="error" role="alert">`, "list": `<li class="empty">`, "enter": `<script nonce="`}
	own := regexp.MustCompile(`class="([^"]* )?(state|tag|done|error|warn|working|bar|sheet|grave|empty|check|buttons|brand|mark|crumb|title|rail|skip|me)[ "]`)
	parts := template.Must(template.New("").Funcs(partFuncs).Parse(uiParts))
	// A page file that defines a part again would replace it everywhere.
	files, _ := filepath.Glob("*.go")
	for _, file := range files {
		src, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range regexp.MustCompile(`{{-?\s*(?:define|block)\s+"([^"]+)"`).FindAllStringSubmatch(string(src), -1) {
			if file != "ui.go" && !strings.HasSuffix(file, "_test.go") && parts.Lookup(m[1]) != nil {
				t.Errorf("%s: %q is a part's name", file, m[1])
			}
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
