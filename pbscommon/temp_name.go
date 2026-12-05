package pbscommon

import "unicode/utf8"

// maxTempBase is how much of a file's name is kept in the name of the
// temporary file a restore writes before renaming it into place. Most file
// systems allow 255 bytes per name; ".proxmox-" plus up to 10 random digits
// plus ".part" take 24, so a full length name would not fit. 231 bytes of
// UTF-8 is never more than 231 UTF-16 units, so the cut is safe on Windows too.
const maxTempBase = 255 - len(".proxmox-") - 10 - len(".part")

// PartTempPattern is the os.CreateTemp pattern for restoring the file called
// base: the name, cut short on a character boundary when it is too long to
// leave room for the temporary suffix.
func PartTempPattern(base string) string {
	if len(base) > maxTempBase {
		cut := maxTempBase
		for cut > 0 && !utf8.RuneStart(base[cut]) {
			cut--
		}
		base = base[:cut]
	}
	return base + ".proxmox-*.part"
}
