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
// api key, --password value and the like, curl's -u user:password, a URL's
// user:password@, an Authorization header and ConvertTo-SecureString; and
// the short options of the programs that take a password in one
// (programFlags: mysql -pSECRET, sshpass -p, 7z -p, zip -P, smbclient -U
// user%password), only after that program's name, so mkdir -p and cp -p
// stay as typed. Each is replaced with PasswordRemoved.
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
	s = scrubProgramFlags(s)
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
	// (-p and the like only after the programs that use them for a
	// password: scrubProgramFlags.)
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
	spans := make([][2]int, 0, len(matches))
	for _, m := range matches {
		spans = append(spans, [2]int{m[len(m)-2], m[len(m)-1]})
	}
	return maskSpans(s, spans)
}

// maskSpans replaces each span of s (in order, not overlapping) with
// scrubMark, keeping its quotes; a span that is only scrubMark already (a
// known secret taken out before) stays. A span that holds the mark and more
// (a known secret's start, say) is replaced whole.
func maskSpans(s string, spans [][2]int) string {
	var b strings.Builder
	last := 0
	for _, sp := range spans {
		vs, ve := sp[0], sp[1]
		if vs < last || ve <= vs {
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

// programFlag is how a program takes a password in a short option of its
// own, which other programs use for something else (mkdir -p, cp -p, ssh
// -p): so it is only taken out after that program's name.
type programFlag struct {
	flag byte
	// attached: -pSECRET; separate: -p SECRET (for mysql that is the
	// database's name, and a prompt for the password: removed all the same,
	// as too much is safer than too little).
	attached, separate bool
	// user: -U user%password (Samba): what follows the % goes.
	user bool
}

var (
	mysqlFlag = programFlag{flag: 'p', attached: true, separate: true}
	sevenZip  = programFlag{flag: 'p', attached: true}
	zipFlag   = programFlag{flag: 'P', attached: true, separate: true}
	sambaFlag = programFlag{flag: 'U', attached: true, separate: true, user: true}
)

// programFlags by program name (lower case, without a folder or .exe).
var programFlags = map[string]programFlag{
	"mysql": mysqlFlag, "mysqldump": mysqlFlag, "mysqladmin": mysqlFlag, "mysqlimport": mysqlFlag,
	"mysqlcheck": mysqlFlag, "mysqlshow": mysqlFlag, "mysqlpump": mysqlFlag, "mysqlbinlog": mysqlFlag,
	"mariadb": mysqlFlag, "mariadb-dump": mysqlFlag, "mariadb-admin": mysqlFlag, "mariadb-import": mysqlFlag,
	"mariadb-check": mysqlFlag, "mariadb-show": mysqlFlag, "mariadb-binlog": mysqlFlag, "mariabackup": mysqlFlag,
	"mariadb-backup": mysqlFlag, "xtrabackup": mysqlFlag,
	"sshpass": {flag: 'p', attached: true, separate: true},
	"7z":      sevenZip, "7za": sevenZip, "7zr": sevenZip, "7zz": sevenZip, "rar": sevenZip, "unrar": sevenZip,
	"zip": zipFlag, "unzip": zipFlag,
	"smbclient": sambaFlag, "rpcclient": sambaFlag, "smbcacls": sambaFlag, "smbget": sambaFlag,
}

// scrubProgramFlags takes out the passwords of programFlags: in each part
// of the command (between ; & | and new lines), after the first word that
// names such a program, its own password option.
func scrubProgramFlags(s string) string {
	toks := commandTokens(s)
	var spans [][2]int
	var prog *programFlag
	for i := 0; i < len(toks); i++ {
		t := toks[i]
		if t.sep {
			prog = nil
			continue
		}
		if prog == nil {
			if pf, ok := programFlags[programName(s[t.start:t.end])]; ok {
				prog = &pf
			}
			continue
		}
		word := s[t.start:t.end]
		long := prog.user && (word == "--user" || strings.HasPrefix(word, "--user="))
		short := len(word) >= 2 && word[0] == '-' && word[1] == prog.flag
		if !long && !short {
			continue
		}
		// The value: in this word (-pSECRET, --user=u%p) or the next one.
		vs, ve := -1, -1
		switch {
		case long && word != "--user":
			vs, ve = t.start+len("--user="), t.end
		case long, short && len(word) == 2:
			if prog.separate || long {
				if i+1 < len(toks) && !toks[i+1].sep {
					i++
					vs, ve = toks[i].start, toks[i].end
				}
			}
		case prog.attached:
			vs, ve = t.start+2, t.end
			if s[vs] == '=' {
				vs++
			}
		}
		if vs < 0 || vs >= ve {
			continue
		}
		if prog.user {
			// user%password: only the password.
			p := strings.IndexByte(s[vs:ve], '%')
			if p < 0 {
				continue
			}
			vs += p + 1
			if vs >= ve {
				continue
			}
		}
		spans = append(spans, [2]int{vs, ve})
	}
	return maskSpans(s, spans)
}

// cmdToken is a word of a command (start, end in the string), or a
// separator between its parts.
type cmdToken struct {
	start, end int
	sep        bool
}

// commandTokens splits a command into words at spaces outside quotes, and
// marks ; & | and new lines outside quotes as separators.
func commandTokens(s string) []cmdToken {
	var out []cmdToken
	start := -1
	var quote byte
	flush := func(end int) {
		if start >= 0 {
			out = append(out, cmdToken{start: start, end: end})
			start = -1
		}
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case quote != 0:
			if c == '\\' && quote == '"' && i+1 < len(s) {
				i++
			} else if c == quote {
				quote = 0
			}
		case c == '"' || c == '\'':
			if start < 0 {
				start = i
			}
			quote = c
		case c == ' ' || c == '\t' || c == '\r':
			flush(i)
		case c == ';' || c == '&' || c == '|' || c == '\n':
			flush(i)
			out = append(out, cmdToken{start: i, end: i + 1, sep: true})
		default:
			if start < 0 {
				start = i
			}
		}
	}
	flush(len(s))
	return out
}

// programName is a command word as a program's name: unquoted, without
// its folder and .exe, in lower case.
func programName(w string) string {
	w = strings.Trim(w, `"'`)
	if i := strings.LastIndexAny(w, `/\`); i >= 0 {
		w = w[i+1:]
	}
	w = strings.ToLower(w)
	return strings.TrimSuffix(w, ".exe")
}
