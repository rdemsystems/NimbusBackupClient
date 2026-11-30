package snapshot

import "errors"

// ErrRunningUnderWOW64 is returned instead of making a shadow copy when a
// 32-bit copy of the program runs on 64-bit Windows (WOW64). Windows makes
// shadow copies there only for 64-bit programs: VSS answers a 32-bit one with
// VSS_E_UNEXPECTED (0x80042302), administrator or not.
var ErrRunningUnderWOW64 = errors.New("this is the 32-bit version of the program, running on 64-bit Windows, where Windows makes shadow copies (VSS) only for 64-bit programs: install the 64-bit version (the installer ending in -x64.msi)")
