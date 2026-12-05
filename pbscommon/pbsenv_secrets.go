package pbscommon

// Secrets and settings from the environment, as proxmox-backup-client reads
// them (pbs-client/src/tools/mod.rs, get_secret_from_env and
// get_credential), so its unit files and scripts work unchanged:
//
//	NAME        the value itself (its first line)
//	NAME_FD     the first line read from that open file descriptor
//	NAME_FILE   the first line of that file
//	NAME_CMD    the first line the command prints (split like a shell line,
//	            run without a shell)
//
// and when none of these is set, the systemd credential of that name in
// $CREDENTIALS_DIRECTORY (LoadCredential= or SetCredential= in a unit), its
// whole content less a final line end.

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
)

// Credential names the official client reads.
const (
	CredPassword           = "proxmox-backup-client.password"
	CredEncryptionPassword = "proxmox-backup-client.encryption-password"
	CredRepository         = "proxmox-backup-client.repository"
	CredFingerprint        = "proxmox-backup-client.fingerprint"
)

// SecretFromEnv reads base (and its _FD, _FILE and _CMD forms), then the
// credential cred ("" for none). found is false when none is set. The value
// is never printed; errors name the variable, not the value.
func SecretFromEnv(base, cred string) (value string, found bool, err error) {
	if v, ok := os.LookupEnv(base); ok {
		return firstLine(v), true, nil
	}
	if v, ok := os.LookupEnv(base + "_FD"); ok {
		fd, err := strconv.Atoi(strings.TrimSpace(v))
		if err != nil || fd < 0 {
			return "", false, fmt.Errorf("unable to parse file descriptor in %s_FD", base)
		}
		f := os.NewFile(uintptr(fd), base+"_FD")
		if f == nil {
			return "", false, fmt.Errorf("%s_FD: file descriptor %d is not open", base, fd)
		}
		defer f.Close()
		line, err := readFirstLine(f)
		if err != nil {
			return "", false, fmt.Errorf("reading %s_FD: %w", base, err)
		}
		return line, true, nil
	}
	if v, ok := os.LookupEnv(base + "_FILE"); ok {
		f, err := os.Open(v)
		if err != nil {
			return "", false, fmt.Errorf("unable to open file in %s_FILE: %w", base, err)
		}
		defer f.Close()
		line, err := readFirstLine(f)
		if err != nil {
			return "", false, fmt.Errorf("reading the file in %s_FILE: %w", base, err)
		}
		return line, true, nil
	}
	if v, ok := os.LookupEnv(base + "_CMD"); ok {
		args, err := SplitShellWords(v)
		if err != nil || len(args) == 0 {
			return "", false, fmt.Errorf("%s_CMD: cannot read the command: %v", base, err)
		}
		cmd := exec.Command(args[0], args[1:]...)
		cmd.Stderr = os.Stderr
		out, err := cmd.Output()
		if err != nil {
			return "", false, fmt.Errorf("the command in %s_CMD failed: %w", base, err)
		}
		return firstLine(string(out)), true, nil
	}
	if cred != "" {
		if v, ok, err := Credential(cred); err != nil || ok {
			return v, ok, err
		}
	}
	return "", false, nil
}

// Credential reads a systemd credential from $CREDENTIALS_DIRECTORY; found is
// false when there is no such directory or credential.
func Credential(name string) (value string, found bool, err error) {
	dir := os.Getenv("CREDENTIALS_DIRECTORY")
	if dir == "" {
		return "", false, nil
	}
	b, err := os.ReadFile(filepath.Join(dir, name))
	if errors.Is(err, os.ErrNotExist) {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("reading the credential %s: %w", name, err)
	}
	return strings.TrimRight(string(b), "\r\n"), true, nil
}

// EncryptionPassword is PBS_ENCRYPTION_PASSWORD in any of its forms, or the
// proxmox-backup-client.encryption-password credential.
func EncryptionPassword() (string, bool, error) {
	return SecretFromEnv("PBS_ENCRYPTION_PASSWORD", CredEncryptionPassword)
}

// NamespaceFromEnv is PBS_NAMESPACE ("" for the root namespace).
func NamespaceFromEnv() string {
	return strings.Trim(os.Getenv("PBS_NAMESPACE"), "/")
}

func firstLine(s string) string {
	if i := strings.IndexAny(s, "\r\n"); i >= 0 {
		return s[:i]
	}
	return s
}

func readFirstLine(r io.Reader) (string, error) {
	line, err := bufio.NewReader(r).ReadString('\n')
	if err != nil && err != io.EOF {
		return "", err
	}
	return firstLine(line), nil
}

// SplitShellWords splits a command line as a POSIX shell would split words:
// spaces separate, 'single' and "double" quotes group, a backslash escapes
// the next character (inside double quotes only before " \ $ and `).
func SplitShellWords(s string) ([]string, error) {
	var words []string
	var cur strings.Builder
	inWord := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == ' ' || c == '\t' || c == '\n':
			if inWord {
				words = append(words, cur.String())
				cur.Reset()
				inWord = false
			}
		case c == '\'':
			j := strings.IndexByte(s[i+1:], '\'')
			if j < 0 {
				return nil, errors.New("unterminated single quote")
			}
			cur.WriteString(s[i+1 : i+1+j])
			i += j + 1
			inWord = true
		case c == '"':
			i++
			for ; i < len(s) && s[i] != '"'; i++ {
				if s[i] == '\\' && i+1 < len(s) && strings.IndexByte("\"\\$`", s[i+1]) >= 0 {
					i++
				}
				cur.WriteByte(s[i])
			}
			if i >= len(s) {
				return nil, errors.New("unterminated double quote")
			}
			inWord = true
		case c == '\\':
			if i+1 >= len(s) {
				return nil, errors.New("a backslash at the end")
			}
			i++
			cur.WriteByte(s[i])
			inWord = true
		default:
			cur.WriteByte(c)
			inWord = true
		}
	}
	if inWord {
		words = append(words, cur.String())
	}
	return words, nil
}
