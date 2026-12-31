// Package keys derives every internal key from the one AGENTRUNTIME_SECRET, so the services share no other state.
package keys

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"regexp"
	"strings"
)

// Secret is the deployment's master secret.
type Secret []byte

var instanceID = regexp.MustCompile(`^[a-z]([a-z0-9-]{0,28}[a-z0-9])?$`)

// ValidInstanceID reports whether id may name an instance: it becomes a host name and part of Docker names.
func ValidInstanceID(id string) bool {
	return instanceID.MatchString(id) && !strings.Contains(id, "--")
}

// CheckInstanceID is ValidInstanceID in words, for the person who typed id.
func CheckInstanceID(id string) error {
	switch {
	case ValidInstanceID(id):
		return nil
	case id == "":
		return errors.New("an ID is missing")
	case strings.Trim(id, "abcdefghijklmnopqrstuvwxyz0123456789-") != "":
		return errors.New("an ID has only a-z, 0-9 and -")
	case id[0] < 'a':
		return errors.New("an ID starts with a letter")
	case len(id) > 30:
		return fmt.Errorf("an ID has at most 30 characters, not %d", len(id))
	}
	return errors.New("an ID does not end with - and has no --")
}

// FromEnv reads AGENTRUNTIME_SECRET.
func FromEnv() (Secret, error) {
	s := os.Getenv("AGENTRUNTIME_SECRET")
	if len(s) < 32 {
		return nil, errors.New("AGENTRUNTIME_SECRET must have at least 32 characters")
	}
	return Secret(s), nil
}

func (s Secret) derive(purpose string) string {
	mac := hmac.New(sha256.New, s)
	mac.Write([]byte(purpose))
	return hex.EncodeToString(mac.Sum(nil))
}

// Manager is the bearer token edge and the admin commands use at the manager.
func (s Secret) Manager() string { return s.derive("manager") }

// KeyAdmin is the bearer token edge uses at egress to manage AI keys.
func (s Secret) KeyAdmin() string { return s.derive("key-admin") }

// Bridge signs the notes for one instance's bridge plugin. An instance knows its own key and no other.
func (s Secret) Bridge(instance string) string { return s.derive("bridge:" + instance) }

// RefreshTokens is the 32 byte key that encrypts the identity provider's refresh tokens in the database.
func (s Secret) RefreshTokens() []byte {
	mac := hmac.New(sha256.New, s)
	mac.Write([]byte("refresh-tokens"))
	return mac.Sum(nil)
}

// LLMToken is what an instance sends to egress in place of a real AI key.
func (s Secret) LLMToken(instance string) string {
	return "ar_" + instance + "_" + s.derive("llm:"+instance)
}

// VerifyLLMToken returns the instance a token belongs to.
func (s Secret) VerifyLLMToken(token string) (instance string, ok bool) {
	rest, found := strings.CutPrefix(token, "ar_")
	if !found {
		return "", false
	}
	instance, _, found = strings.Cut(rest, "_")
	if !found || !ValidInstanceID(instance) {
		return "", false
	}
	return instance, hmac.Equal([]byte(token), []byte(s.LLMToken(instance)))
}
