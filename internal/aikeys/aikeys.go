// Package aikeys keeps the company's AI keys and says which one an instance uses. An instance has one key at most;
// a key may serve many. Only egress and its admin commands use the keys; the manager reads just the provider.
package aikeys

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"

	"github.com/faetschi/agentruntime/internal/keys"
)

// The providers, by Pi Roam's names for them. Each is also the first part of the path at egress.
const (
	OpenCode   = "opencode"
	OpenCodeGo = "opencode-go"
	Anthropic  = "anthropic"
	// Gateway is the optional AI gateway behind egress; the key's secret is a virtual key of it.
	Gateway = "gateway"
)

// Providers are all a key can have.
var Providers = []string{OpenCode, OpenCodeGo, Anthropic, Gateway}

// FromPlan is the provider for the value of AGENTRUNTIME_OPENCODE_PLAN.
func FromPlan(plan string) (string, error) {
	switch plan {
	case "", "zen":
		return OpenCode, nil
	case "go":
		return OpenCodeGo, nil
	}
	return "", errors.New("AGENTRUNTIME_OPENCODE_PLAN must be zen or go")
}

const (
	// Default is what an unassigned instance uses: OPENCODE_API_KEY, if set.
	Default = "default"
	// None means no company key: people sign in to a plan of their own inside the instance.
	None = "none"
)

// Dir is where the file is, in egress and the manager.
const Dir = "/keys"

type Key struct {
	Provider string `json:"provider"`
	Secret   string `json:"secret"`
	// Use is what a gateway key offers in an instance: anthropic, openai, google, or <gateway provider>/<model>
	// for an OpenAI-compatible one.
	Use []string `json:"use,omitempty"`
}

var validUse = regexp.MustCompile(`^(anthropic|openai|google|[a-z0-9]([a-z0-9-]{0,38}[a-z0-9])?/[A-Za-z0-9._:/@+-]{1,100})$`)

// ValidModel says whether s is <provider>/<model>, with the provider as Pi Roam or the gateway names it.
func ValidModel(s string) bool { return strings.Contains(s, "/") && validUse.MatchString(s) }

type file struct {
	Keys      map[string]Key    `json:"keys"`
	Instances map[string]string `json:"instances"` // instance -> key name or None
}

// Store is the key file in Dir, and the default key. The manager's default has a provider and a stand-in secret.
type Store struct {
	Dir     string
	Default Key
}

func (s Store) path() string { return filepath.Join(s.Dir, "ai-keys.json") }

func (s Store) read() (file, error) {
	f := file{Keys: map[string]Key{}, Instances: map[string]string{}}
	raw, err := os.ReadFile(s.path())
	if errors.Is(err, fs.ErrNotExist) {
		return f, nil
	}
	if err != nil {
		return f, err
	}
	if err := json.Unmarshal(raw, &f); err != nil {
		return f, errors.New("the AI key file is damaged") // the error could quote a key
	}
	return f, nil
}

var changing sync.Mutex // the admin page's assignments may arrive together

// ErrFile is a failure of the file itself, and not a refusal of what was asked for.
var ErrFile = errors.New("the AI key file can't be changed")

func (s Store) change(edit func(*file) error) error {
	var refused error
	err := s.rewrite(func(f *file) error { refused = edit(f); return refused })
	if err != nil && refused == nil {
		return fmt.Errorf("%w: %w", ErrFile, err)
	}
	return err
}

// rewrite reads, edits and writes the file, alone: the admin page (egress) and the command (another process) both do.
func (s Store) rewrite(edit func(*file) error) error {
	changing.Lock()
	defer changing.Unlock()
	unlock, err := lockDir(s.Dir)
	if err != nil {
		return err
	}
	defer unlock()
	f, err := s.read()
	if err != nil {
		return err
	}
	if err := edit(&f); err != nil {
		return err
	}
	raw, err := json.Marshal(f)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(s.Dir, "ai-keys-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name()) // gone already when all went well
	_, err = tmp.Write(raw)
	if err := errors.Join(err, tmp.Chmod(0o640), tmp.Sync(), tmp.Close()); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), s.path())
}

// For returns the key an instance uses and its name. ok is false when it has none.
func (s Store) For(instance string) (name string, k Key, ok bool, err error) {
	f, err := s.read()
	if err != nil {
		return "", k, false, err
	}
	name, k, ok = s.of(f, instance)
	return name, k, ok, nil
}

func (s Store) of(f file, instance string) (name string, k Key, ok bool) {
	name, assigned := f.Instances[instance]
	if !assigned {
		return Default, s.Default, s.Default.Secret != ""
	}
	k, ok = f.Keys[name] // None is never a key's name
	return name, k, ok
}

var validName = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,38}[a-z0-9])?$`)

// CheckName says what is wrong with the name of a key.
func CheckName(name string) error {
	switch {
	case name == Default || name == None:
		return fmt.Errorf("the name %s is taken: it has a meaning of its own", name)
	case validName.MatchString(name):
		return nil
	case name == "":
		return errors.New("a key needs a name")
	case strings.Trim(name, "abcdefghijklmnopqrstuvwxyz0123456789-") != "":
		return errors.New("a key name has only a-z, 0-9 and -")
	case len(name) > 40:
		return fmt.Errorf("a key name has at most 40 characters, not %d", len(name))
	}
	return errors.New("a key name starts and ends with a letter or digit")
}

// Set adds a key or replaces it for every instance that uses it.
func (s Store) Set(name string, k Key) error {
	if err := Valid(name, k); err != nil {
		return err
	}
	return s.change(func(f *file) error { f.Keys[name] = k; return nil })
}

// Save is Set for someone who said which of the two they mean, so that nobody replaces a key by accident.
func (s Store) Save(name string, k Key, replace bool) error {
	if err := Valid(name, k); err != nil {
		return err
	}
	return s.change(func(f *file) error {
		if _, exists := f.Keys[name]; exists && !replace {
			return fmt.Errorf("there is a key %q already, replace it or choose another name", name)
		} else if !exists && replace {
			return fmt.Errorf("no key %q", name)
		}
		f.Keys[name] = k
		return nil
	})
}

// Valid checks a new key. Its errors never quote what was given: someone may type a key into the wrong field.
func Valid(name string, k Key) error {
	if err := CheckName(name); err != nil {
		return err
	}
	if !slices.Contains(Providers, k.Provider) {
		return errors.New("the provider is opencode, opencode-go, anthropic or gateway")
	}
	if (k.Provider == Gateway) != (len(k.Use) > 0) || slices.ContainsFunc(k.Use, func(u string) bool { return !validUse.MatchString(u) }) {
		return errors.New("a gateway key, and only it, needs to say what it may use: anthropic, openai, google or <gateway provider>/<model>")
	}
	if k.Secret == "" || regexp.MustCompile(`[^!-~]`).MatchString(k.Secret) {
		return errors.New("that is not an API key")
	}
	return nil
}

// Remove deletes a key. inUse are the instances known to use it, which get None: the default key could cost money
// nobody agreed to. If others use it by now, nothing is changed.
func (s Store) Remove(name string, inUse ...string) error {
	return s.change(func(f *file) error {
		if _, ok := f.Keys[name]; !ok {
			return fmt.Errorf("no key %q", name)
		}
		users := f.users(name)
		if len(inUse) == 0 && len(users) > 0 {
			return fmt.Errorf("key %q is still used by %v, assign them another one first", name, users)
		}
		if !slices.Equal(users, slices.Sorted(slices.Values(inUse))) {
			return errors.New("the instances that use it have changed, look again")
		}
		for _, instance := range users {
			f.Instances[instance] = None
		}
		delete(f.Keys, name)
		return nil
	})
}

// Assign gives an instance a key, Default or None.
func (s Store) Assign(instance, name string) error {
	_, err := s.Reassign(instance, name)
	return err
}

// Unassign forgets an instance's assignment, also when the instance is deleted. A later one of that ID starts afresh.
func (s Store) Unassign(instance string) error { return s.Assign(instance, Default) }

// Reassign is Assign, and reports whether a running instance must be stopped and opened again to show the right models.
// The default key's presence may not be known to the caller, so moving to it counts as a change.
func (s Store) Reassign(instance, name string) (reopen bool, err error) {
	if !keys.ValidInstanceID(instance) {
		return false, fmt.Errorf("%q is not an instance ID", instance)
	}
	err = s.change(func(f *file) error {
		_, before, had := s.of(*f, instance)
		if name == Default {
			delete(f.Instances, instance)
		} else if _, ok := f.Keys[name]; ok || name == None {
			f.Instances[instance] = name
		} else {
			return fmt.Errorf("no key %q", name)
		}
		_, after, has := s.of(*f, instance)
		reopen = had != has || before.Provider != after.Provider || !slices.Equal(before.Use, after.Use) || name == Default
		return nil
	})
	return reopen && err == nil, err
}

func (f file) users(name string) []string {
	var users []string
	for instance, n := range f.Instances {
		if n == name {
			users = append(users, instance)
		}
	}
	slices.Sort(users)
	return users
}

// GatewaySecrets are the virtual keys by name, for asking the gateway about them.
func (s Store) GatewaySecrets() (map[string]string, error) {
	f, err := s.read()
	out := map[string]string{}
	for name, k := range f.Keys {
		if k.Provider == Gateway {
			out[name] = k.Secret
		}
	}
	return out, err
}

// Entry is one line of List. It never holds the key itself.
type Entry struct {
	Name      string   `json:"name"`
	Provider  string   `json:"provider"`
	Instances []string `json:"instances"`
	Use       []string `json:"use,omitempty"`
	// Budget is nil for a key that is not the gateway's, and when the gateway did not answer.
	Budget      *Budget `json:"budget,omitempty"`
	BudgetError bool    `json:"budgetError,omitempty"` // the gateway did not answer
	// Tokens is the key's token limit, counted in tokens, and nil without one.
	Tokens *Budget `json:"tokens,omitempty"`
	// What the budget may not stop, as <gateway provider>/<model>, if no token limit does: models whose tokens have cost
	// nothing so far, and those of the company's own providers that nobody has used since the budget started.
	NoPrice      []string `json:"noPrice,omitempty"`
	PriceUnknown []string `json:"priceUnknown,omitempty"`
}

// Budget is what a gateway key may spend and has spent, in US dollars. The gateway estimates it.
type Budget struct {
	Limit  float64 `json:"limit"` // 0 when the key has none
	Spent  float64 `json:"spent"`
	Period string  `json:"period"`           // as the gateway gives it, such as 1M
	Resets string  `json:"resets,omitempty"` // RFC 3339, if known
	// ResetsExpected means that Resets is wrong if the budget was made to follow the calendar after its last start.
	ResetsExpected bool `json:"resetsExpected,omitempty"`
	// Partial means that the key has no budget of its own; this one is for a part of its models.
	Partial bool `json:"partial,omitempty"`
}

// List returns the keys, and instances with None.
func (s Store) List() ([]Entry, error) {
	f, err := s.read()
	if err != nil {
		return nil, err
	}
	var out []Entry
	for _, name := range slices.Sorted(maps.Keys(f.Keys)) {
		out = append(out, Entry{Name: name, Provider: f.Keys[name].Provider, Instances: f.users(name), Use: f.Keys[name].Use})
	}
	if own := f.users(None); len(own) > 0 {
		out = append(out, Entry{Name: None, Instances: own})
	}
	return out, nil
}
