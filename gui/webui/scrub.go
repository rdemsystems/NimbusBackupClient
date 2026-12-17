package webui

import (
	"net/url"
	"regexp"
	"sort"
	"strings"
)

// PasswordRemoved stands in the access log for a password, token or
// passphrase taken out of a Backup Set's command (Scrub).
const PasswordRemoved = "[password removed]"

// Scrub takes the secrets out of s, a command typed on the web page, before
// it is written to the access log. First every secret the service knows
// (secrets: the password just typed again, the servers' tokens and
// passwords, the mail password, the encryption key passphrases), also in its
// URL-encoded forms, wherever it appears; then the values of the common ways
// a command carries a password (scrubRules): name=value or name:value for a
// name ending in password, passwd, pass, pwd, passphrase, secret, token or
// api key, --password value and the like, -p value, /p:value, curl's -u
// user:password, a URL's user:password@, an Authorization header and
// ConvertTo-SecureString. Each is replaced with PasswordRemoved.
//
// A secret is replaced however short it is: a log line made hard to read is
// better than a password in it.
func Scrub(s string, secrets []string) string {
	if s == "" {
		return s
	}
	// While the rules run, what was taken out is scrubMark, which has no
	// space (a bare value runs to the next space) and holds nothing a
	// secret or a rule could match; it becomes PasswordRemoved at the end.
	s = strings.ReplaceAll(s, scrubMark, "")
	if forms := secretForms(secrets); len(forms) > 0 {
		pairs := make([]string, 0, 2*len(forms))
		for _, f := range forms {
			pairs = append(pairs, f, scrubMark)
		}
		// One pass, the longest first at each place (argument order).
		s = strings.NewReplacer(pairs...).Replace(s)
	}
	for _, re := range scrubRules {
		s = replaceValues(re, s)
	}
	return strings.ReplaceAll(s, scrubMark, PasswordRemoved)
}

// scrubMark stands for PasswordRemoved inside Scrub.
const scrubMark = "\x00"

// secretForms is each non-empty secret and its URL-encoded forms (a space
// as + or %20), longest first, so a secret that holds another is replaced
// whole.
func secretForms(secrets []string) []string {
	seen := map[string]bool{}
	var out []string
	add := func(v string) {
		if v != "" && !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	for _, sec := range secrets {
		add(sec)
		add(url.QueryEscape(sec))
		add(strings.ReplaceAll(url.QueryEscape(sec), "+", "%20"))
		add(url.PathEscape(sec))
	}
	sort.SliceStable(out, func(i, j int) bool { return len(out[i]) > len(out[j]) })
	return out
}

// A value: quoted (to the closing quote that is not escaped; an unclosed
// quote to the end) or bare, to the next space. A bare value takes in what
// follows it up to the space (a ; or | too): too much removed is safer than
// a password cut in half.
const scrubValue = `("(?:[^"\\]|\\.)*"?|'(?:[^'\\]|\\.)*'?|[^\s"']\S*)`

// The words a name that holds a password ends in.
const scrubNames = `(?:password|passwd|passwort|passphrase|pass|pwd|secret|token|api[_-]?key)`

// scrubRules each have the value to remove as their last group.
var scrubRules = []*regexp.Regexp{
	// scheme://user:password@host (the user stays).
	regexp.MustCompile(`([A-Za-z][A-Za-z0-9+.-]*://[^\s:/@"']*:)([^\s/@"']+)@`),
	// An Authorization header's credentials, and a Bearer token anywhere.
	regexp.MustCompile(`(?i)(\bauthorization"?\s*[=:]\s*"?(?:basic|bearer|token)\s+)` + scrubValue),
	regexp.MustCompile(`(?i)(\bbearer\s+)` + scrubValue),
	// name=value or name:value, also --name=value, PGPASSWORD=value,
	// "password": "value" and openssl's pass:value.
	regexp.MustCompile(`(?i)([A-Za-z0-9_.-]*` + scrubNames + `"?\s*[=:]\s*)` + scrubValue),
	// --password value, -pass value, /password value (a flag, then the value).
	regexp.MustCompile(`(?i)((?:^|[\s"'(])(?:--?|/)[A-Za-z0-9_-]*` + scrubNames + `\s+)` + scrubValue),
	// -p value, -p=value, /p:value (sshpass, mysql and others). Not -print
	// or -path: the value must follow a space or =.
	regexp.MustCompile(`((?:^|[\s"'(])(?:-p(?:\s+|=)|/p:))` + scrubValue),
	// curl -u user:password, --user user:password.
	regexp.MustCompile(`((?:^|\s)(?:-u|--user)(?:\s+|=)["']?[^\s:"']+:)` + scrubValue),
	// PowerShell: ConvertTo-SecureString 'x' or -String 'x'.
	regexp.MustCompile(`(?i)(ConvertTo-SecureString\s+(?:-String\s+)?)` + scrubValue),
}

// replaceValues replaces the last group of each match of re in s with
// scrubMark, keeping its quotes, and leaves a value that is only scrubMark
// (a known secret taken out before) as it is. A value that holds the mark
// and more (a known secret's start, say) is replaced whole.
func replaceValues(re *regexp.Regexp, s string) string {
	matches := re.FindAllStringSubmatchIndex(s, -1)
	if matches == nil {
		return s
	}
	var b strings.Builder
	last := 0
	for _, m := range matches {
		vs, ve := m[len(m)-2], m[len(m)-1]
		if vs < 0 || ve <= vs {
			continue
		}
		v := s[vs:ve]
		if strings.Trim(v, `"'`) == scrubMark {
			continue
		}
		b.WriteString(s[last:vs])
		switch q := v[0]; q {
		case '"', '\'':
			b.WriteByte(q)
			b.WriteString(scrubMark)
			if len(v) > 1 && v[len(v)-1] == q {
				b.WriteByte(q)
			}
		default:
			b.WriteString(scrubMark)
			// A bare value runs to the space: a quote it ends in most likely
			// closes the string it stands in ("Authorization: Bearer x").
			if e := v[len(v)-1]; len(v) > 1 && (e == '"' || e == '\'') {
				b.WriteByte(e)
			}
		}
		last = ve
	}
	b.WriteString(s[last:])
	return b.String()
}
