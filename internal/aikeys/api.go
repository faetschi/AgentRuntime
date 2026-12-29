package aikeys

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"
)

// egress's API for the admin page. It names keys and never carries one.
const (
	ListPath   = "/_agentruntime/keys"   // GET
	AssignPath = "/_agentruntime/assign" // POST Assignment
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
	res, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("egress: %w", err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		var refusal struct{ Message string }
		if json.NewDecoder(res.Body).Decode(&refusal) != nil || refusal.Message == "" {
			return errors.New("egress: " + res.Status)
		}
		return errors.New(refusal.Message)
	}
	return json.NewDecoder(res.Body).Decode(out)
}
