package manager

import (
	"encoding/json"
	"slices"

	"github.com/moby/profiles/seccomp"
	"github.com/opencontainers/runtime-spec/specs-go"
)

// The ioctl commands that change which project a file, or what is made in a folder, belongs to. XFS counts the disk
// limit by project, and a file's owner may change that. FS_IOC_SETFLAGS does it by clearing a folder's inherit flag.
var refusedIoctls = []uint32{
	0x401c5820, // FS_IOC_FSSETXATTR
	0x40086602, // FS_IOC_SETFLAGS
	0x40046602, // FS_IOC32_SETFLAGS, the same from a 32-bit program
}

// seccompOptions are instance containers' security options: Docker's default profile without refusedIoctls. The newer
// system call for the same, file_setattr, is not in the default profile, so it is refused already.
func seccompOptions() []string {
	profile := seccomp.DefaultProfile()
	for _, call := range profile.Syscalls {
		call.Names = slices.DeleteFunc(call.Names, func(name string) bool { return name == "ioctl" })
	}
	profile.Syscalls = append(profile.Syscalls, ioctlsExcept(refusedIoctls)...)
	raw, err := json.Marshal(profile)
	if err != nil {
		panic(err) // plain data only
	}
	return []string{"seccomp=" + string(raw)}
}

// ioctlsExcept allows every ioctl command but these. A rule that refuses one would lose against any that allows it, and
// "not equal" compares 64 bits while the kernel uses the lower 32. So each rule allows the commands that begin, from the
// highest of the 32 bits, like a refused one and differ in the next bit, unless another refused one begins like that.
func ioctlsExcept(refused []uint32) []*seccomp.Syscall {
	var rules []*seccomp.Syscall
	seen := map[[2]uint32]bool{}
	for bit := range 32 {
		mask := ^uint32(0) << bit
		for _, command := range refused {
			begin := (command ^ 1<<bit) & mask
			if seen[[2]uint32{mask, begin}] || slices.ContainsFunc(refused, func(other uint32) bool { return other&mask == begin }) {
				continue
			}
			seen[[2]uint32{mask, begin}] = true
			rules = append(rules, &seccomp.Syscall{LinuxSyscall: specs.LinuxSyscall{
				Names: []string{"ioctl"}, Action: specs.ActAllow,
				Args: []specs.LinuxSeccompArg{{Index: 1, Value: uint64(mask), ValueTwo: uint64(begin), Op: specs.OpMaskedEqual}},
			}})
		}
	}
	return rules
}
