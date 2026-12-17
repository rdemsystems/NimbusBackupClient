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
// passwords, the mail password, the encryption key passphrases), also in the
// forms a command writes it in (URL-encoded, in upper or lower case hex;
// escaped for a shell, cmd or PowerShell; with its quotes doubled), wherever
// it appears; a secret shorter than shortSecret only as a whole word. Then
// the values of the common ways a command carries a password (scrubRules):
// name=value or name:value for a name with password, passwd, pass, pwd,
// passphrase, secret, token or api key in it (AWS_SECRET_ACCESS_KEY,
// clientSecret) and environment variables ending in _KEY or _TOKEN, --password
// value and the like (--secret-access-key value), curl's -u user:password,
// lftp's -u user,password, a URL's user:password@, an Authorization header
// and ConvertTo-SecureString; and the options of the programs that take a
// password in one (programFlags: mysql -pSECRET, sshpass -p, 7z -p, rar -hp,
// zip -P, sqlcmd -P, smbclient -U user%password, net use's password), only
// after that program's name, so mkdir -p and cp -p stay as typed, also in a
// command given in quotes to another (cmd /c "...", sh -c '...'). Each is
// replaced with PasswordRemoved.
func Scrub(s string, secrets []string) string {
	if s == "" {
		return s
	}
	// While the rules run, what was taken out is scrubMark, which has no
	// space (a bare value runs to the next space) and holds nothing a
	// secret or a rule could match; it becomes PasswordRemoved at the end.
	s = strings.ReplaceAll(s, scrubMark, "")
	long, short := secretForms(secrets)
	if len(long) > 0 {
		pairs := make([]string, 0, 2*len(long))
		for _, f := range long {
			pairs = append(pairs, f, scrubMark)
		}
		// One pass, the longest first at each place (argument order).
		s = strings.NewReplacer(pairs...).Replace(s)
	}
	for _, f := range short {
		s = replaceWord(s, f)
	}
	for _, r := range scrubRules {
		s = replaceValues(r, s)
	}
	s = scrubProgramFlags(s)
	return strings.ReplaceAll(s, scrubMark, PasswordRemoved)
}

// scrubMark stands for PasswordRemoved inside Scrub.
const scrubMark = "\x00"

// shortSecret is the length under which a secret is only taken out as a
// whole word: replacing every "ab" in a line would make it unreadable and
// tell the secret by what is missing.
const shortSecret = 4

// secretForms is each non-empty secret in the forms a command can hold it
// in, longest first, so a secret that holds another is replaced whole:
// those of secrets shorter than shortSecret apart (short).
func secretForms(secrets []string) (long, short []string) {
	seen := map[string]bool{}
	for _, sec := range secrets {
		if sec == "" {
			continue
		}
		for _, f := range forms(sec) {
			if f == "" || seen[f] {
				continue
			}
			seen[f] = true
			if len(sec) < shortSecret {
				short = append(short, f)
			} else {
				long = append(long, f)
			}
		}
	}
	byLength := func(l []string) {
		sort.SliceStable(l, func(i, j int) bool { return len(l[i]) > len(l[j]) })
	}
	byLength(long)
	byLength(short)
	return long, short
}

// forms is sec as typed, URL-encoded (a space as + or %20, the hex in
// upper and lower case), escaped for a POSIX shell (a backslash before each
// special character; a single quote in a single-quoted string closed, put
// in and opened again), for cmd (^) and PowerShell (a backtick), and with
// its quotes doubled.
func forms(sec string) []string {
	out := []string{sec}
	for _, e := range []string{url.QueryEscape(sec), strings.ReplaceAll(url.QueryEscape(sec), "+", "%20"), url.PathEscape(sec)} {
		out = append(out, e, lowerHex(e))
	}
	out = append(out,
		escapeEach(sec, " \t\"'`$\\!&;|<>()*?[]#~{}", "\\"),
		strings.ReplaceAll(sec, "'", `'\''`),
		strings.ReplaceAll(sec, "'", `'"'"'`),
		escapeEach(sec, "&|<>^\"", "^"),
		escapeEach(sec, "`$\"'", "`"),
		strings.ReplaceAll(sec, `"`, `""`),
		strings.ReplaceAll(sec, "'", "''"),
		strings.ReplaceAll(sec, `"`, `\"`),
	)
	return out
}

// escapeEach puts esc before each character of s that is in chars.
func escapeEach(s, chars, esc string) string {
	var b strings.Builder
	for _, r := range s {
		if strings.ContainsRune(chars, r) {
			b.WriteString(esc)
		}
		b.WriteRune(r)
	}
	return b.String()
}

// lowerHex writes the hex digits of each %XX in s in lower case.
func lowerHex(s string) string {
	b := []byte(s)
	for i := 0; i+2 < len(b); i++ {
		if b[i] == '%' {
			for j := i + 1; j <= i+2; j++ {
				if b[j] >= 'A' && b[j] <= 'F' {
					b[j] += 'a' - 'A'
				}
			}
		}
	}
	return string(b)
}

// replaceWord replaces f in s where it stands alone: not next to a letter
// or a digit.
func replaceWord(s, f string) string {
	word := func(c byte) bool {
		return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c >= 0x80
	}
	var b strings.Builder
	i := 0
	for {
		j := strings.Index(s[i:], f)
		if j < 0 {
			break
		}
		j += i
		end := j + len(f)
		if (j == 0 || !word(s[j-1])) && (end == len(s) || !word(s[end])) {
			b.WriteString(s[i:j])
			b.WriteString(scrubMark)
		} else {
			b.WriteString(s[i : j+1])
			end = j + 1
		}
		i = end
	}
	b.WriteString(s[i:])
	return b.String()
}

// A value: quoted (to the closing quote that is not escaped; an unclosed
// quote to the end) or bare, to the next space. A bare value takes in what
// follows it up to the space (a ; or | too): too much removed is safer than
// a password cut in half.
const scrubValue = `("(?:[^"\\]|\\.)*"?|'(?:[^'\\]|\\.)*'?|[^\s"']\S*)`

// The words a name that holds a password has in it.
const scrubNames = `(?:password|passwd|passwort|passphrase|pass|pwd|secret|token|api[_-]?key)`

// The same words as the part of a camelCase name after its first
// (clientSecret, secretAccessKey).
const scrubCamel = `(?:Password|Passwd|Passphrase|Pwd|Secret|Token|ApiKey)`

// scrubRule is a pattern whose last group is the value to remove; with
// notValue, a match whose name (the first group) ends in one of
// notSecretEnds is left (--password-file /etc/x, SECRET_NAME=).
type scrubRule struct {
	re       *regexp.Regexp
	notValue bool
}

// notSecretEnds are the last parts of a name whose value names where a
// secret is, or something about it, not the secret.
var notSecretEnds = regexp.MustCompile(`(?:(?i:[_.-](?:file|path|dir|env|fd|cmd|command|prompt|stdin|length|policy|type|name|url|endpoint|expiry|expires|ttl|hint|id))|` +
	`[a-z0-9](?:File|Path|Dir|Env|Command|Prompt|Length|Policy|Type|Name|Url|URL|Endpoint|Expiry|Expires|Ttl|Hint|Id|ID))"?\s*[=:]?\s*$`)

func rule(re string) scrubRule      { return scrubRule{re: regexp.MustCompile(re)} }
func namedRule(re string) scrubRule { return scrubRule{re: regexp.MustCompile(re), notValue: true} }

// scrubRules each have the value to remove as their last group.
var scrubRules = []scrubRule{
	// scheme://user:password@host (the user stays).
	rule(`([A-Za-z][A-Za-z0-9+.-]*://[^\s:/@"']*:)([^\s/@"']+)@`),
	// An Authorization header's credentials, and a Bearer token anywhere.
	rule(`(?i)(\bauthorization"?\s*[=:]\s*"?(?:basic|bearer|token)\s+)` + scrubValue),
	rule(`(?i)(\bbearer\s+)` + scrubValue),
	// name=value or name:value, the name ending in one of the words: also
	// --name=value, PGPASSWORD=value, "password": "value" and openssl's
	// pass:value.
	rule(`(?i)([A-Za-z0-9_.-]*` + scrubNames + `"?\s*[=:]\s*)` + scrubValue),
	// The word as a part of the name, between _ . or -: AWS_SECRET_ACCESS_KEY=,
	// --secret-access-key=, client_secret_value:.
	namedRule(`(?i)((?:^|[^A-Za-z0-9_.-])-{0,2}(?:[A-Za-z0-9]+[_.-])*` + scrubNames + `(?:[_.-][A-Za-z0-9]+)+"?\s*[=:]\s*)` + scrubValue),
	// camelCase: clientSecret=, secretAccessKey:, "SecretAccessKey": "...".
	namedRule(`((?:^|[^A-Za-z0-9])(?:[A-Za-z0-9]*[a-z0-9]` + scrubCamel + `|(?i:` + scrubNames + `)[A-Z][a-z0-9]+)(?:[A-Z][a-z0-9]*)*"?\s*[=:]\s*)` + scrubValue),
	// An environment variable ending in _KEY, _TOKEN or the like:
	// SSH_PRIVATE_KEY=..., GITHUB_TOKEN=..., $env:STORAGE_KEY = '...'.
	rule(`((?:^|[^A-Za-z0-9_])[A-Z][A-Z0-9_]*_(?:KEY|TOKEN|SECRET|CREDENTIALS?|AUTH)\s*=\s*)` + scrubValue),
	// --password value, -pass value, /password value (a flag, then the
	// value), also with more after the word (--secret-access-key value).
	namedRule(`(?i)((?:^|[\s"'(])(?:--?|/)[A-Za-z0-9_-]*` + scrubNames + `(?:[_-][A-Za-z0-9]+)*\s+)` + scrubValue),
	// (-p and the like only after the programs that use them for a
	// password: scrubProgramFlags.)
	// curl -u user:password, --user user:password.
	rule(`((?:^|\s)(?:-u|--user)(?:\s+|=)["']?[^\s:"']+:)` + scrubValue),
	// aws configure set aws_secret_access_key value (and the session token).
	rule(`(?i)(\baws\s+configure\s+set\s+\S*(?:secret|token|key)\S*\s+)` + scrubValue),
	// lftp -u user,password, also in lftp -c "open -u user,password host".
	rule(`(?i)(\blftp\b[^;&|\n]*?\s-u\s+["']?[^\s,"']*,)([^\s"']+)`),
	// PowerShell: ConvertTo-SecureString 'x' or -String 'x'.
	rule(`(?i)(ConvertTo-SecureString\s+(?:-String\s+)?)` + scrubValue),
}

// replaceValues replaces the last group of each match of r in s with
// scrubMark, keeping its quotes, and leaves a value that is only scrubMark
// (a known secret taken out before) as it is. A value that holds the mark
// and more (a known secret's start, say) is replaced whole.
func replaceValues(r scrubRule, s string) string {
	matches := r.re.FindAllStringSubmatchIndex(s, -1)
	if matches == nil {
		return s
	}
	spans := make([][2]int, 0, len(matches))
	for _, m := range matches {
		if m[len(m)-2] < 0 {
			continue
		}
		if r.notValue && m[2] >= 0 && notSecretEnds.MatchString(s[m[2]:m[3]]) {
			continue
		}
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

// programFlag is how a program takes a password in an option of its own,
// which other programs use for something else (mkdir -p, cp -p, ssh -p):
// so it is only taken out after that program's name.
type programFlag struct {
	// opts are the options (-p; rar also -hp).
	opts []string
	// attached: -pSECRET; separate: -p SECRET (for mysql that is the
	// database's name, and a prompt for the password: removed all the same,
	// as too much is safer than too little).
	attached, separate bool
	// userSep: the option holds user<sep>password (smbclient -U user%pw,
	// lftp -u user,pw): what follows sep goes. --user=... too.
	userSep byte
}

var (
	mysqlFlag = programFlag{opts: []string{"-p"}, attached: true, separate: true}
	sevenZip  = programFlag{opts: []string{"-p"}, attached: true}
	rarFlag   = programFlag{opts: []string{"-hp", "-p"}, attached: true}
	zipFlag   = programFlag{opts: []string{"-P"}, attached: true, separate: true}
	sambaFlag = programFlag{opts: []string{"-U"}, attached: true, separate: true, userSep: '%'}
	sqlFlag   = programFlag{opts: []string{"-P"}, attached: true, separate: true}
)

// programFlags by program name (lower case, without a folder or .exe).
var programFlags = map[string]programFlag{
	"mysql": mysqlFlag, "mysqldump": mysqlFlag, "mysqladmin": mysqlFlag, "mysqlimport": mysqlFlag,
	"mysqlcheck": mysqlFlag, "mysqlshow": mysqlFlag, "mysqlpump": mysqlFlag, "mysqlbinlog": mysqlFlag,
	"mariadb": mysqlFlag, "mariadb-dump": mysqlFlag, "mariadb-admin": mysqlFlag, "mariadb-import": mysqlFlag,
	"mariadb-check": mysqlFlag, "mariadb-show": mysqlFlag, "mariadb-binlog": mysqlFlag, "mariabackup": mysqlFlag,
	"mariadb-backup": mysqlFlag, "xtrabackup": mysqlFlag,
	"sshpass": {opts: []string{"-p"}, attached: true, separate: true},
	"7z":      sevenZip, "7za": sevenZip, "7zr": sevenZip, "7zz": sevenZip, "rar": rarFlag, "unrar": rarFlag, "winrar": rarFlag,
	"zip": zipFlag, "unzip": zipFlag,
	"smbclient": sambaFlag, "rpcclient": sambaFlag, "smbcacls": sambaFlag, "smbget": sambaFlag,
	"sqlcmd": sqlFlag, "bcp": sqlFlag, "osql": sqlFlag,
	"lftp": {opts: []string{"-u"}, separate: true, userSep: ','},
}

// scrubProgramFlags takes out the passwords of programFlags and net use:
// in each part of the command (between ; & | and new lines), after the
// first word that names such a program, its own password option; and the
// same inside a quoted word, which can be a command given to another (cmd
// /c "mysqldump -pX db", sh -c 'mysql -pX').
func scrubProgramFlags(s string) string {
	spans := programSpans(s, 0, len(s), 0)
	sort.Slice(spans, func(i, j int) bool { return spans[i][0] < spans[j][0] })
	return maskSpans(s, spans)
}

// programSpans finds the password spans in s[from:to] (depth: how many
// quotes deep, at most 3).
func programSpans(s string, from, to, depth int) [][2]int {
	toks := commandTokens(s[from:to])
	for i := range toks {
		toks[i].start += from
		toks[i].end += from
	}
	var spans [][2]int
	var prog *programFlag
	netUse := 0 // 1: after net, 2: after net use
	for i := 0; i < len(toks); i++ {
		t := toks[i]
		if t.sep {
			prog, netUse = nil, 0
			continue
		}
		// A quoted word: a command inside it, perhaps.
		if depth < 3 && t.end-t.start > 2 && (s[t.start] == '"' || s[t.start] == '\'') && s[t.end-1] == s[t.start] {
			spans = append(spans, programSpans(s, t.start+1, t.end-1, depth+1)...)
		}
		// The word without the quotes around it ("-pX").
		ws, we := t.start, t.end
		if we-ws >= 2 && (s[ws] == '"' || s[ws] == '\'') && s[we-1] == s[ws] {
			ws, we = ws+1, we-1
		}
		word := s[ws:we]
		switch netUse {
		case 1:
			netUse = 0
			if strings.EqualFold(word, "use") {
				netUse = 2
			}
			continue
		case 2:
			// net use [drive|*] [\\server\share] [password|*] [/options]
			if isDrive(word) || word == "*" || strings.HasPrefix(word, `\\`) || strings.HasPrefix(word, "//") || strings.HasPrefix(word, "/") {
				continue
			}
			spans = append(spans, [2]int{ws, we})
			continue
		}
		if prog == nil {
			name := programName(word)
			if name == "net" || name == "net1" {
				netUse = 1
				continue
			}
			if pf, ok := programFlags[name]; ok {
				prog = &pf
			}
			continue
		}
		vs, ve := -1, -1
		if prog.userSep != 0 && strings.HasPrefix(word, "--user") {
			switch {
			case word == "--user":
				if i+1 < len(toks) && !toks[i+1].sep {
					i++
					vs, ve = toks[i].start, toks[i].end
				}
			case strings.HasPrefix(word, "--user="):
				vs, ve = ws+len("--user="), we
			}
		} else {
			for _, opt := range prog.opts {
				if !strings.HasPrefix(word, opt) {
					continue
				}
				if word == opt {
					if prog.separate && i+1 < len(toks) && !toks[i+1].sep {
						i++
						vs, ve = toks[i].start, toks[i].end
					}
				} else if prog.attached {
					vs, ve = ws+len(opt), we
					if s[vs] == '=' {
						vs++
					}
				}
				break
			}
		}
		if vs < 0 || vs >= ve {
			continue
		}
		if prog.userSep != 0 {
			// user<sep>password: only the password.
			p := strings.IndexByte(s[vs:ve], prog.userSep)
			if p < 0 {
				continue
			}
			vs += p + 1
			// A quote that closes the value stays.
			if ve-1 > vs && (s[ve-1] == '"' || s[ve-1] == '\'') {
				ve--
			}
			if vs >= ve {
				continue
			}
		}
		spans = append(spans, [2]int{vs, ve})
	}
	return spans
}

// isDrive is a drive letter as net use takes it (Z:).
func isDrive(w string) bool {
	return len(w) == 2 && w[1] == ':' && (w[0]|0x20) >= 'a' && (w[0]|0x20) <= 'z'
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
