package aikeys

import (
	"os"
	"strings"
	"testing"
)

func TestKeys(t *testing.T) {
	s := Store{Dir: t.TempDir(), Default: Key{Provider: OpenCode, Secret: "company"}}
	want := func(instance, name, secret string) {
		t.Helper()
		n, k, ok, err := s.For(instance)
		if err != nil || n != name || k.Secret != secret || ok != (secret != "") {
			t.Fatalf("%s: %q %+v %v %v", instance, n, k, ok, err)
		}
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	refused := func(err error) {
		t.Helper()
		if err == nil {
			t.Fatal("accepted")
		}
		if strings.Contains(err.Error(), "secret-") {
			t.Fatal("the error shows a key")
		}
	}
	want("it", Default, "company")

	// One key for several instances, several keys, and one of its own.
	must(s.Set("office", Key{Provider: OpenCode, Secret: "secret-1"}))
	must(s.Set("lab", Key{Provider: Anthropic, Secret: "secret-2"}))
	must(s.Assign("legal", "office"))
	must(s.Assign("marketing", "office"))
	must(s.Assign("it", "lab"))
	must(s.Assign("alice", None))
	want("legal", "office", "secret-1")
	want("marketing", "office", "secret-1")
	want("it", "lab", "secret-2")
	want("alice", None, "")
	want("bob", Default, "company")

	refused(s.Remove("office"))
	refused(s.Remove("nope"))
	refused(s.Assign("it", "nope"))
	refused(s.Assign("Not valid", "lab"))
	for _, name := range []string{"", Default, None, "a b", "-a"} {
		refused(s.Set(name, Key{Provider: OpenCode, Secret: "secret-3"}))
	}
	refused(s.Set("x", Key{Provider: "pro", Secret: "secret-3"}))
	refused(s.Set("x", Key{Provider: OpenCode, Secret: "secret-3\n"}))
	refused(s.Set("x", Key{Provider: OpenCode, Secret: ""}))
	refused(s.Set("x", Key{Provider: OpenCode, Secret: "secret-3", Use: []string{"openai"}}))
	for _, use := range [][]string{nil, {"mistral"}, {"office/"}, {"Office/m"}, {"openai", "a b/m"}} {
		refused(s.Set("x", Key{Provider: Gateway, Secret: "secret-3", Use: use}))
	}
	must(s.Set("gw", Key{Provider: Gateway, Secret: "secret-gw", Use: []string{"anthropic", "office/meta/llama:8b"}}))
	must(s.Remove("gw"))

	must(s.Set("office", Key{Provider: OpenCode, Secret: "secret-new"})) // replaced for all its instances
	want("marketing", "office", "secret-new")
	must(s.Assign("it", Default))
	want("it", Default, "company")
	// a deleted instance's assignment goes too, and nothing is left that would stop the key's removal
	must(s.Assign("gone", "lab"))
	must(s.Unassign("gone"))
	must(s.Unassign("gone"))
	want("gone", Default, "company")
	if reopen, err := s.Reassign("bob", None); err != nil || !reopen {
		t.Fatal(reopen, err)
	}
	if reopen, err := s.Reassign("bob", None); err != nil || reopen {
		t.Fatal("nothing changed:", reopen, err)
	}
	must(s.Unassign("bob"))
	must(s.Remove("lab"))

	list, err := s.List()
	must(err)
	if len(list) != 2 || list[0].Name != "office" || len(list[0].Instances) != 2 || list[1].Name != None {
		t.Fatalf("%+v", list)
	}

	must(os.WriteFile(s.path(), []byte(`{"keys": secret-1`), 0o600))
	_, _, ok, err := s.For("legal")
	if ok {
		t.Fatal("a damaged file fell back to another key")
	}
	refused(err)
}
