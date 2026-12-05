//go:build darwin

#include "textflag.h"

// Trampolines to the libSystem ACL functions imported in
// filemeta_mac_darwin.go, the same shape golang.org/x/sys/unix uses for its
// darwin calls (the instructions are the same on amd64 and arm64).

TEXT libc_acl_get_link_np_trampoline<>(SB),NOSPLIT,$0-0
	JMP	libc_acl_get_link_np(SB)
GLOBL	·libc_acl_get_link_np_trampoline_addr(SB), RODATA, $8
DATA	·libc_acl_get_link_np_trampoline_addr(SB)/8, $libc_acl_get_link_np_trampoline<>(SB)

TEXT libc_acl_set_link_np_trampoline<>(SB),NOSPLIT,$0-0
	JMP	libc_acl_set_link_np(SB)
GLOBL	·libc_acl_set_link_np_trampoline_addr(SB), RODATA, $8
DATA	·libc_acl_set_link_np_trampoline_addr(SB)/8, $libc_acl_set_link_np_trampoline<>(SB)

TEXT libc_acl_to_text_trampoline<>(SB),NOSPLIT,$0-0
	JMP	libc_acl_to_text(SB)
GLOBL	·libc_acl_to_text_trampoline_addr(SB), RODATA, $8
DATA	·libc_acl_to_text_trampoline_addr(SB)/8, $libc_acl_to_text_trampoline<>(SB)

TEXT libc_acl_from_text_trampoline<>(SB),NOSPLIT,$0-0
	JMP	libc_acl_from_text(SB)
GLOBL	·libc_acl_from_text_trampoline_addr(SB), RODATA, $8
DATA	·libc_acl_from_text_trampoline_addr(SB)/8, $libc_acl_from_text_trampoline<>(SB)

TEXT libc_acl_free_trampoline<>(SB),NOSPLIT,$0-0
	JMP	libc_acl_free(SB)
GLOBL	·libc_acl_free_trampoline_addr(SB), RODATA, $8
DATA	·libc_acl_free_trampoline_addr(SB)/8, $libc_acl_free_trampoline<>(SB)
