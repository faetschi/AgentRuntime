package manager

import (
	"encoding/json"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/moby/profiles/seccomp"
	"github.com/opencontainers/runtime-spec/specs-go"
)

// The rules are checked as Docker gets them, against every command there is.
func TestIoctlRules(t *testing.T) {
	var profile seccomp.Seccomp
	if err := json.Unmarshal([]byte(strings.TrimPrefix(seccompOptions()[0], "seccomp=")), &profile); err != nil {
		t.Fatal(err)
	}
	if profile.DefaultAction != specs.ActErrno || profile.DefaultErrnoRet == nil || *profile.DefaultErrnoRet != 1 {
		t.Error("what no rule allows is not refused with EPERM:", profile.DefaultAction)
	}
	var rules [][2]uint32 // mask and value
	for _, call := range profile.Syscalls {
		if slices.Contains(call.Names, "file_setattr") {
			t.Error("file_setattr is in a rule")
		}
		if !slices.Contains(call.Names, "ioctl") {
			continue
		}
		if len(call.Names) != 1 || call.Action != specs.ActAllow || call.Includes != nil || call.Excludes != nil || len(call.Args) != 1 {
			t.Fatalf("ioctl rule: %+v", call)
		}
		// Nothing of the upper 32 bits in a rule: they change nothing, as in the kernel.
		a := call.Args[0]
		if a.Index != 1 || a.Op != specs.OpMaskedEqual || a.Value>>32 != 0 || a.ValueTwo>>32 != 0 {
			t.Fatalf("ioctl rule: %+v", a)
		}
		rules = append(rules, [2]uint32{uint32(a.Value), uint32(a.ValueTwo)})
	}
	slices.Reverse(rules) // the widest first, only to be done sooner
	allowed := func(command uint32) bool {
		for _, r := range rules {
			if command&r[0] == r[1] {
				return true
			}
		}
		return false
	}
	const parts = 64
	refused := make([][]uint32, parts)
	var wg sync.WaitGroup
	for part := range parts {
		wg.Go(func() {
			for n := range uint32(1 << 32 / parts) {
				if command := uint32(part)*(1<<32/parts) + n; !allowed(command) {
					refused[part] = append(refused[part], command)
				}
			}
		})
	}
	wg.Wait()
	if got := slices.Concat(refused...); !slices.Equal(got, []uint32{0x40046602, 0x40086602, 0x401c5820}) {
		t.Errorf("refused: %#x", got)
	}
	t.Logf("%d rules, %d bytes", len(rules), len(seccompOptions()[0]))
}
