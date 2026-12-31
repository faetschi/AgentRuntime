// Package note signs the short notes edge hands to an instance's bridge plugin (plugins/bridge/note.ts checks them).
package note

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"time"
)

// Lifetime is how long a note is good for. Each also works only once.
const Lifetime = 60 * time.Second

type claims struct {
	Aud     string   `json:"aud"`
	Exp     int64    `json:"exp"`
	Jti     string   `json:"jti"`
	Act     string   `json:"act"`
	Sub     string   `json:"sub,omitempty"`
	Name    string   `json:"name,omitempty"`
	Role    string   `json:"role,omitempty"`
	Members []string `json:"members,omitzero"`
	Admins  []string `json:"admins,omitzero"`

	Project  string            `json:"project,omitempty"`
	Projects map[string]string `json:"projects,omitzero"`
}

// Login signs in user sub, shown as name, with role "admin" or "member". For one whose rights are limited, project is
// the name of their own project, else "".
func Login(key, instance, sub, name, role, project string) string {
	return sign(key, claims{Aud: instance, Act: "login", Sub: sub, Name: name, Role: role, Project: project})
}

// Sync ends the sign-ins of everyone whose user ID is not in members, and sets the others' roles.
// admins are those of the members who are admins, and projects names the own project of each whose rights are limited.
func Sync(key, instance string, members, admins []string, projects map[string]string) string {
	return sign(key, claims{Aud: instance, Act: "sync", Members: append([]string{}, members...), Admins: append([]string{}, admins...), Projects: projects})
}

func sign(key string, c claims) string {
	c.Exp = time.Now().Add(Lifetime).Unix()
	c.Jti = rand.Text()
	raw, err := json.Marshal(c)
	if err != nil {
		panic(err) // strings and numbers only
	}
	body := base64.RawURLEncoding.EncodeToString(raw)
	mac := hmac.New(sha256.New, []byte(key))
	mac.Write([]byte(body))
	return body + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}
