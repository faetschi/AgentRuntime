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
}

// Login signs in user sub, shown as name, with role "admin" or "member".
func Login(key, instance, sub, name, role string) string {
	return sign(key, claims{Aud: instance, Act: "login", Sub: sub, Name: name, Role: role})
}

// Sync ends the sign-ins of everyone whose user ID is not in members, and sets the others' roles.
// admins are those of the members who are admins.
func Sync(key, instance string, members, admins []string) string {
	return sign(key, claims{Aud: instance, Act: "sync", Members: append([]string{}, members...), Admins: append([]string{}, admins...)})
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
