package edge

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"

	"github.com/faetschi/agentruntime/internal/aikeys"
	"github.com/faetschi/agentruntime/internal/keys"
	"github.com/faetschi/agentruntime/internal/store"
)

// The checks at the fields of the admin forms. The page's script asks for them while someone types, and the forms use the
// same ones when they arrive, so the browser has no rules of its own that could differ.

// fieldCheck is what is wrong with one field.
type fieldCheck struct {
	Message string `json:"message"`           // "" when nothing is
	Suggest string `json:"suggest,omitempty"` // an ID that is free
	Old     bool   `json:"old,omitempty"`     // a deleted instance had this ID
}

func (a *admin) check(kind, value string) (c fieldCheck, err error) {
	value = strings.TrimSpace(value)
	var wrong error
	switch kind {
	case "display":
		_, wrong = store.CheckName(value)
	case "name": // of a new instance
		_, wrong = store.CheckName(value)
		c.Suggest, err = a.store.FreeInstanceID(value)
	case "id":
		if wrong = keys.CheckInstanceID(value); wrong == nil {
			var missing store.NoInstance
			if has := a.store.HasInstance(value); has == nil {
				wrong = fmt.Errorf("“%s” is taken", value)
			} else if !errors.As(has, &missing) {
				return c, has
			} else if c.Old, err = a.store.WasDeleted(value); c.Old {
				wrong = fmt.Errorf("a deleted instance had the ID “%s”, and its data may still be there", value)
			}
		}
		if wrong != nil && err == nil {
			c.Suggest, err = a.store.FreeInstanceID(value)
		}
	case "user":
		if wrong = store.CheckUserName(value); wrong == nil {
			var all []store.User
			all, err = a.store.Users()
			if slices.ContainsFunc(all, func(u store.User) bool { return u.Name == strings.ToLower(value) }) {
				wrong = fmt.Errorf("“%s” is taken", strings.ToLower(value))
			}
		}
	case "key":
		if wrong = aikeys.CheckName(value); wrong == nil {
			var listing aikeys.Listing
			listing, err = a.listKeys()
			if slices.ContainsFunc(listing.Keys, func(k aikeys.Entry) bool { return k.Name == value }) {
				wrong = fmt.Errorf("“%s” is taken", value)
			}
		}
	default:
		return c, errors.New("no such check: " + kind)
	}
	if wrong != nil {
		c.Message = sentence(wrong)
	}
	return c, err
}

// checkField answers the script. It is a POST so that what someone types gets into no address and no log.
func (a *admin) checkField() {
	c, err := a.check(a.r.PostFormValue("field"), a.r.PostFormValue("value"))
	if err != nil {
		slog.Warn("checking a field", "error", err)
		a.answer(http.StatusServiceUnavailable, reply{Error: tryAgain})
		return
	}
	a.answer(http.StatusOK, c)
}

// wrong checks fields of a form, given as kind and value in turn, and returns what is wrong with them.
func (a *admin) wrong(fields ...string) (map[string]fieldCheck, error) {
	found := map[string]fieldCheck{}
	for i := 0; i < len(fields); i += 2 {
		c, err := a.check(fields[i], fields[i+1])
		if err != nil {
			return nil, err
		}
		if c.Message != "" {
			found[fields[i]] = c
		}
	}
	return found, nil
}

// reply is what the script gets for a form it sent, in place of a page or a redirect.
type reply struct {
	Done    string `json:"done,omitempty"` // what a redirect would name; only then it is saved
	Message string `json:"message,omitempty"`
	Error   string `json:"error,omitempty"`
}

// scripted reports whether the page's script sent this, and not the browser itself.
func (a *admin) scripted() bool { return a.r.Header.Get("Accept") == "application/json" }

func (a *admin) answer(status int, what any) {
	a.w.Header().Set("Content-Type", "application/json")
	a.w.WriteHeader(status)
	if err := json.NewEncoder(a.w).Encode(what); err != nil {
		slog.Warn("answering the script", "error", err)
	}
}

// userNamed is the user name for what was typed or picked, which may also be the name people see.
func userNamed(users []store.User, typed string) (string, error) {
	typed = strings.TrimSpace(typed)
	var found []string
	for _, u := range users {
		if u.Name == strings.ToLower(typed) {
			return u.Name, nil
		}
		if strings.EqualFold(u.Display, typed) {
			found = append(found, u.Name)
		}
	}
	switch len(found) {
	case 0:
		return "", fmt.Errorf("nobody is called “%s”", typed)
	case 1:
		return found[0], nil
	}
	return "", fmt.Errorf("%d people are called “%s”: type the user name, such as %s", len(found), typed, found[0])
}

// instanceNamed is the instance for what was typed or picked: its ID or name.
func instanceNamed(instances []store.Instance, typed string) (string, error) {
	typed = strings.TrimSpace(typed)
	var found []string
	for _, i := range instances {
		if i.ID == typed {
			return i.ID, nil
		}
		if strings.EqualFold(i.Name, typed) {
			found = append(found, i.ID)
		}
	}
	switch len(found) {
	case 0:
		return "", fmt.Errorf("there is no instance “%s”", typed)
	case 1:
		return found[0], nil
	}
	return "", fmt.Errorf("%d instances are called “%s”: type the ID, such as %s", len(found), typed, found[0])
}

// owners are the instances only one person is in, with that person: a key for a person is the key of theirs.
func owners(all []store.Membership) map[string]string {
	alone := map[string]string{}
	for _, m := range all {
		if _, more := alone[m.Instance]; more {
			alone[m.Instance] = ""
		} else {
			alone[m.Instance] = m.User
		}
	}
	for id, user := range alone {
		if user == "" {
			delete(alone, id)
		}
	}
	return alone
}
