// Package lowmem is imported for its effect: it keeps the program on 4 KB pages. Debian hands out 2 MB pages by default, which
// costs each of our small programs about 4 MB. It has no dependencies, so it runs before most other packages fill the heap.
package lowmem

import "syscall"

const setTHPDisable = 41 // PR_SET_THP_DISABLE

func init() { _, _, _ = syscall.RawSyscall6(syscall.SYS_PRCTL, setTHPDisable, 1, 0, 0, 0, 0) }
