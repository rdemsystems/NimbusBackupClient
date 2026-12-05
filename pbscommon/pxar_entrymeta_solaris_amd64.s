//go:build solaris

#include "textflag.h"

// solSysvicall6 calls a libc function through the runtime, as
// golang.org/x/sys/unix does for its Solaris calls (asm_solaris_amd64.s).

TEXT ·solSysvicall6(SB),NOSPLIT,$0-88
	JMP	syscall·sysvicall6(SB)
