package webui

// SystemOptions are the settings of the computer's own sign-in
// (SystemAuth).
type SystemOptions struct {
	// Policy adds administrator groups (and on Linux, sudo's rights).
	Policy AdminPolicy
	// Debug writes to the service log (nil: nowhere).
	Debug func(string)
}
