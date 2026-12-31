package edge

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/faetschi/agentruntime/internal/aikeys"
	"github.com/faetschi/agentruntime/internal/managerapi"
)

// The JSON the admin pages in the browser work with. It has no rules of its own: reading takes what the drawn pages
// take, and a change goes through the handler of its form, which answers with an outcome.

const apiPath = "/admin/api/"

// outcome is what became of a change: one of the three.
type outcome struct {
	Done  string   `json:"done,omitempty"`  // done, in words
	Error string   `json:"error,omitempty"` // refused, and why
	Ask   []string `json:"ask,omitempty"`   // not done: say yes to this first, with confirm=yes
}

func (d data) text(key string) string    { s, _ := d[key].(string); return s }
func (d data) texts(key string) []string { s, _ := d[key].([]string); return s }

func (a *admin) answer(status int, v any) {
	a.w.Header().Set("Content-Type", "application/json")
	a.w.WriteHeader(status)
	if err := json.NewEncoder(a.w).Encode(v); err != nil {
		slog.Warn("answering a page", "error", err)
	}
}

// meter is how much of a limit is taken.
type meter struct {
	Text    string `json:"text"`  // the amount, or why it is not known
	Limit   string `json:"limit"` // "" when there is none
	Percent int    `json:"percent"`
	Level   string `json:"level"` // near, over or ""
}

func meterOf(s size, limit string) meter {
	m := meter{Text: s.Text, Limit: limit, Percent: s.Percent}
	switch {
	case s.Over:
		m.Level = "over"
	case s.Near():
		m.Level = "near"
	}
	return m
}

type jsonMember struct {
	Name     string   `json:"name"`
	Display  string   `json:"display"`
	Admin    bool     `json:"admin"`
	Disabled bool     `json:"disabled"`
	Warnings []string `json:"warnings"` // of removing them
}

type jsonPerson struct {
	Name     string `json:"name"`
	Display  string `json:"display"`
	Disabled bool   `json:"disabled"`
}

type jsonJob struct {
	ID      int64  `json:"id"`
	Action  string `json:"action"`
	State   string `json:"state"`
	Message string `json:"message"`
	By      string `json:"by"`
	At      string `json:"at"`
}

type jsonKey struct {
	Name     string `json:"name"`
	Provider string `json:"provider"` // "" for none, and for a default key that is not set
}

type jsonBudget struct {
	Unknown  bool   `json:"unknown"` // the gateway did not answer
	Spent    string `json:"spent"`
	Limit    string `json:"limit"` // "" when there is none, and then nobody knows what was spent
	Percent  int    `json:"percent"`
	Word     string `json:"word"`
	Over     bool   `json:"over"`
	Period   string `json:"period"`
	Resets   string `json:"resets"`
	Expected bool   `json:"expected"` // resets is not certain
	Partial  bool   `json:"partial"`  // it covers only some of the key's models
}

type jsonInstance struct {
	Me          string       `json:"me"`
	ID          string       `json:"id"`
	Name        string       `json:"name"`
	Address     string       `json:"address"`
	State       string       `json:"state"`
	KeepRunning bool         `json:"keepRunning"`
	Idle        string       `json:"idle"`
	Busy        bool         `json:"busy"`
	Lamp        string       `json:"lamp"`
	Word        string       `json:"word"`
	Members     []jsonMember `json:"members"`
	Others      []jsonPerson `json:"others"`
	Jobs        []jsonJob    `json:"jobs"`
	Failed      []jsonJob    `json:"failed"`

	Measured    bool   `json:"measured"` // memory and answers are known
	Memory      *meter `json:"memory"`
	AnsweredAt  string `json:"answeredAt"`
	StartedAt   string `json:"startedAt"`
	OutOfMemory string `json:"outOfMemory"`

	Disk         meter  `json:"disk"`
	Tmp          *meter `json:"tmp"`
	DiskEnforced string `json:"diskEnforced"`
	DiskMeasured string `json:"diskMeasured"`

	KeysDown bool        `json:"keysDown"`
	Key      string      `json:"key"`
	Keys     []jsonKey   `json:"keys"`
	Budget   *jsonBudget `json:"budget"` // of the key in use, if it has one to know
}

func jsonJobs(rows []jobRow, names map[string]string) []jsonJob {
	out := make([]jsonJob, len(rows))
	for n, j := range rows {
		by := names[j.Actor]
		if by == "" {
			by = j.Actor
		}
		out[n] = jsonJob{j.ID, j.Action, j.State, j.Message, by, j.At}
	}
	return out
}

func (a *admin) instanceJSON() {
	v, ok := a.readInstance()
	if !ok {
		return
	}
	if v.Deleted {
		notFound(a.w, a.r)
		return
	}
	i := v.Row
	var m managerapi.Health
	if i.State == managerapi.Running {
		all, _ := a.healths(a.r.Context()) // without an answer it is not measured
		m = all[i.ID]
	}
	h := healthOf(i.State, i.Job, m, i.Disk)
	out := jsonInstance{
		Me: a.me.Display, ID: i.ID, Name: i.Name, Address: i.ID + "." + a.host, State: i.State, KeepRunning: i.KeepRunning,
		Idle: a.idleText(), Busy: v.Busy, Lamp: h.Kind, Word: h.Word,
		Members: make([]jsonMember, len(i.Members)), Others: make([]jsonPerson, len(v.Others)),
		Jobs: jsonJobs(v.Jobs, v.Names), Failed: jsonJobs(v.Failed, v.Names),
		Measured: h.Measured,
		Disk:     meterOf(i.Disk.Home, i.Disk.Limit), DiskEnforced: i.Disk.Enforced,
		KeysDown: v.KeyErr != nil,
	}
	for n, p := range i.Members {
		out.Members[n] = jsonMember{p.User, v.Names[p.User], p.Admin, p.Disabled, lockouts(v.Memberships, p.User, i.ID)}
	}
	for n, u := range v.Others {
		out.Others[n] = jsonPerson{u.Name, u.Display, u.Disabled}
	}
	if h.Measured {
		out.AnsweredAt, out.StartedAt, out.OutOfMemory = m.AnsweredAt, m.StartedAt, m.OutOfMemory
		if h.Memory != nil {
			memory := meterOf(*h.Memory, h.Limit)
			out.Memory = &memory
		}
	}
	if i.Disk.Tmp.Text != "" {
		tmp := meterOf(i.Disk.Tmp, i.Disk.Limit)
		out.Tmp = &tmp
	}
	if !v.Measured.IsZero() {
		out.DiskMeasured = v.Measured.UTC().Format(time.RFC3339)
	}
	if v.KeyErr == nil {
		out.Key, _, _ = strings.Cut(i.Key, " ") // without "(not set)"
		out.Keys = []jsonKey{{aikeys.Default, v.Listing.DefaultProvider}, {aikeys.None, ""}}
		for _, k := range v.Listing.Keys {
			if k.Name != aikeys.None {
				out.Keys = append(out.Keys, jsonKey{k.Name, k.Provider})
			}
			if k.Name == out.Key {
				out.Budget = jsonBudgetOf(k)
			}
		}
	}
	a.answer(http.StatusOK, out)
}

func jsonBudgetOf(k aikeys.Entry) *jsonBudget {
	b := budgetOf(k)
	if b == nil {
		return nil
	}
	out := &jsonBudget{Unknown: b.Unknown, Spent: b.Spent, Limit: b.Limit, Percent: b.Share.Percent, Word: b.Word(), Over: b.Share.Over}
	if k.Budget != nil {
		out.Period, out.Resets, out.Expected, out.Partial = k.Budget.Period, k.Budget.Resets, k.Budget.ResetsExpected, k.Budget.Partial
	}
	return out
}

// instance is the page of an instance: the script's, unless this binary has none or there is only an end to tell.
func (a *admin) instance() {
	if a.app != nil && a.store.HasInstance(a.r.PathValue("id")) == nil {
		a.startApp()
		return
	}
	a.instancePage(http.StatusOK, nil)
}
