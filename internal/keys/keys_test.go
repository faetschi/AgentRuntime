package keys

import "testing"

func TestLLMToken(t *testing.T) {
	s := Secret("0123456789012345678901234567890123")
	tok := s.LLMToken("it")
	if id, ok := s.VerifyLLMToken(tok); !ok || id != "it" {
		t.Fatalf("own token refused: %q %v", id, ok)
	}
	for _, bad := range []string{"", "ar_", "ar_it_", tok + "0", "ar_legal" + tok[len("ar_it"):], "x" + tok} {
		if _, ok := s.VerifyLLMToken(bad); ok {
			t.Errorf("accepted %q", bad)
		}
	}
}

func TestValidInstanceID(t *testing.T) {
	for id, want := range map[string]bool{"it": true, "a": true, "team-1": true, "": false, "-a": false, "a-": false, "A": false, "a_b": false, "a.b": false, "a--b": false, "1a": false} {
		if ValidInstanceID(id) != want {
			t.Errorf("%q: want %v", id, want)
		}
	}
}
