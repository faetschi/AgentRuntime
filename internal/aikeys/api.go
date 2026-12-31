package aikeys

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"time"
)

// egress's API for the admin page. It takes keys and never gives one out.
const (
	ListPath   = "/_agentruntime/keys"   // GET
	AssignPath = "/_agentruntime/assign" // POST Assignment
	SavePath   = "/_agentruntime/save"   // POST Saving
	RemovePath = "/_agentruntime/remove" // POST Removal
)

// Listing is what there is to assign.
type Listing struct {
	DefaultProvider string  `json:"defaultProvider"` // "" when OPENCODE_API_KEY is not set
	Keys            []Entry `json:"keys"`            // with an entry named None for the instances that have none
}

// Assignment gives an instance a key, Default or None.
type Assignment struct {
	Instance string `json:"instance"`
	Key      string `json:"key"`
}

// Assigned answers an Assignment.
type Assigned struct {
	Reopen bool `json:"reopen"` // see Store.Reassign
}

// Saving creates a key, or replaces one.
type Saving struct {
	Name    string `json:"name"`
	Key     Key    `json:"key"`
	Replace bool   `json:"replace"`
}

// Removal deletes a key that these instances use, see Store.Remove.
type Removal struct {
	Name  string   `json:"name"`
	InUse []string `json:"inUse"`
}

// Client calls the API.
type Client struct {
	BaseURL string
	Token   string
}

var client = &http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{}} // never through a proxy

// List returns the keys and who uses them.
func (c Client) List(ctx context.Context) (l Listing, err error) {
	err = c.call(ctx, http.MethodGet, ListPath, nil, &l)
	return l, err
}

// Assign gives an instance a key, Default or None.
func (c Client) Assign(ctx context.Context, instance, key string) (reopen bool, err error) {
	var out Assigned
	err = c.call(ctx, http.MethodPost, AssignPath, Assignment{instance, key}, &out)
	return out.Reopen, err
}

// Save creates a key, or replaces one.
func (c Client) Save(ctx context.Context, name string, k Key, replace bool) error {
	return c.call(ctx, http.MethodPost, SavePath, Saving{name, k, replace}, &struct{}{})
}

// Remove deletes a key that only these instances use. They get None.
func (c Client) Remove(ctx context.Context, name string, inUse []string) error {
	return c.call(ctx, http.MethodPost, RemovePath, Removal{name, inUse}, &struct{}{})
}

// ErrNoAnswer means that nobody knows whether a change was made. People see it, so it names no address.
var ErrNoAnswer = errors.New("the service that keeps the keys gave no clear answer. This may have been done, check the list")

func (c Client) call(ctx context.Context, method, path string, in, out any) error {
	var body bytes.Buffer
	if in != nil {
		if err := json.NewEncoder(&body).Encode(in); err != nil {
			return err
		}
	}
	req, err := http.NewRequestWithContext(ctx, method, c.BaseURL+path, &body)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.Token)
	unclear := func(why any) error {
		slog.Warn("no clear answer from egress", "path", path, "reason", why)
		return ErrNoAnswer
	}
	res, err := client.Do(req)
	if err != nil {
		return unclear(err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		var refusal struct{ Message string }
		if res.StatusCode >= 500 || json.NewDecoder(res.Body).Decode(&refusal) != nil || refusal.Message == "" {
			return unclear(res.Status)
		}
		return errors.New(refusal.Message)
	}
	if err := json.NewDecoder(res.Body).Decode(out); err != nil {
		return unclear(err)
	}
	return nil
}
