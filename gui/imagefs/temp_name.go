package imagefs

import "unicode/utf8"

// partTempPattern is the os.CreateTemp pattern for writing the file called
// base. It matches pbscommon.PartTempPattern (this module cannot import
// pbscommon): the name is cut short on a character boundary so that a 255
// byte name still leaves room for ".proxmox-", 10 random digits and ".part".
func partTempPattern(base string) string {
	const limit = 255 - len(".proxmox-") - 10 - len(".part")
	if len(base) > limit {
		cut := limit
		for cut > 0 && !utf8.RuneStart(base[cut]) {
			cut--
		}
		base = base[:cut]
	}
	return base + ".proxmox-*.part"
}
