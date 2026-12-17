package main

import "sync/atomic"

// The secrets in the settings, as a list kept apart from the settings
// themselves: the web interface's access log takes them out of what it
// writes, and it writes on requests nobody has signed in for (a refused
// sign-in, a lockout). Reading the settings' maps there, while a change
// writes them, would crash the service; so the list is made where the
// settings are read from and written to disk (LoadConfig, Config.Save),
// by the goroutine that owns them then, and handed over whole.

var knownSecrets atomic.Pointer[[]string]

// configSecretList is every secret in c: every server's token or password
// and key passphrase, the oldest settings' own, the mail password and the
// network shares' passwords. Empty ones are left out.
func configSecretList(c *Config) []string {
	if c == nil {
		return nil
	}
	var out []string
	add := func(s ...string) {
		for _, v := range s {
			if v != "" {
				out = append(out, v)
			}
		}
	}
	add(c.Secret, c.Password, c.EncryptionKeyPassphrase, c.SMTPPassword)
	for _, p := range c.PBSServers {
		if p != nil {
			add(p.Secret, p.Password, p.EncryptionKeyPassphrase)
		}
	}
	for _, l := range c.ShareLogins {
		if l != nil {
			add(l.Password)
		}
	}
	return out
}

// publishConfigSecrets makes c's secrets the known ones. The caller owns c
// for the moment (it is loading or saving it).
func publishConfigSecrets(c *Config) {
	if c == nil {
		return
	}
	s := configSecretList(c)
	knownSecrets.Store(&s)
}

// knownConfigSecrets is the secrets last published: safe from any
// goroutine.
func knownConfigSecrets() []string {
	if p := knownSecrets.Load(); p != nil {
		return *p
	}
	return nil
}
