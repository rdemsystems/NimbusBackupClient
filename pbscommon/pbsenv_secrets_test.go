package pbscommon

import (
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strconv"
	"testing"
)

func clearSecretEnv(t *testing.T, base string) {
	for _, n := range []string{base, base + "_FD", base + "_FILE", base + "_CMD", "CREDENTIALS_DIRECTORY"} {
		t.Setenv(n, "")
		os.Unsetenv(n)
	}
}

func TestSecretFromEnvForms(t *testing.T) {
	const base = "PBS_TEST_SECRET"
	dir := t.TempDir()

	clearSecretEnv(t, base)
	if _, ok, err := SecretFromEnv(base, "cred-x"); ok || err != nil {
		t.Fatalf("nothing set: %v %v", ok, err)
	}

	t.Setenv(base, "plain\nsecond")
	if v, ok, _ := SecretFromEnv(base, ""); !ok || v != "plain" {
		t.Fatalf("plain: %q", v)
	}
	os.Unsetenv(base)

	f := filepath.Join(dir, "pw")
	if err := os.WriteFile(f, []byte("fromfile\r\nignored\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv(base+"_FILE", f)
	if v, ok, _ := SecretFromEnv(base, ""); !ok || v != "fromfile" {
		t.Fatalf("file: %q", v)
	}
	t.Setenv(base+"_FILE", filepath.Join(dir, "missing"))
	if _, _, err := SecretFromEnv(base, ""); err == nil {
		t.Fatal("a missing file gave no error")
	}
	os.Unsetenv(base + "_FILE")

	if runtime.GOOS != "windows" {
		t.Setenv(base+"_CMD", `sh -c "printf 'fromcmd\nmore'"`)
		if v, ok, err := SecretFromEnv(base, ""); !ok || v != "fromcmd" || err != nil {
			t.Fatalf("cmd: %q %v", v, err)
		}
		os.Unsetenv(base + "_CMD")

		t.Setenv(base+"_FD", strconv.Itoa(pipeFD(t, "fromfd\n")))
		if v, ok, err := SecretFromEnv(base, ""); !ok || v != "fromfd" || err != nil {
			t.Fatalf("fd: %q %v", v, err)
		}
		os.Unsetenv(base + "_FD")
	}

	t.Setenv("CREDENTIALS_DIRECTORY", dir)
	if err := os.WriteFile(filepath.Join(dir, "cred-x"), []byte("fromcred\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if v, ok, _ := SecretFromEnv(base, "cred-x"); !ok || v != "fromcred" {
		t.Fatalf("credential: %q", v)
	}
	if _, ok, _ := SecretFromEnv(base, "cred-none"); ok {
		t.Fatal("a missing credential was found")
	}
}

func TestApplyPBSEnvVarsSecretForms(t *testing.T) {
	clearSecretEnv(t, "PBS_PASSWORD")
	for _, n := range []string{"PBS_REPOSITORY", "PBS_SERVER", "PBS_PORT", "PBS_DATASTORE", "PBS_AUTH_ID", "PBS_FINGERPRINT"} {
		t.Setenv(n, "")
		os.Unsetenv(n)
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "pw"), []byte("tok-secret\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PBS_PASSWORD_FILE", filepath.Join(dir, "pw"))
	t.Setenv("CREDENTIALS_DIRECTORY", dir)
	_ = os.WriteFile(filepath.Join(dir, CredRepository), []byte("u@pbs!t@host1:8008:store1\n"), 0o600)
	_ = os.WriteFile(filepath.Join(dir, CredFingerprint), []byte("aa:bb\n"), 0o600)
	var url, auth, secret, store, fp string
	ApplyPBSEnvVars(&url, &auth, &secret, &store, &fp)
	if secret != "tok-secret" || url != "https://host1:8008" || store != "store1" || auth != "u@pbs!t" || fp != "aa:bb" {
		t.Fatalf("got %q %q %q %q %q", url, auth, secret, store, fp)
	}
}

func TestSplitShellWords(t *testing.T) {
	got, err := SplitShellWords(`pass show "pbs/my key" 'a b' c\ d "x\"y"`)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"pass", "show", "pbs/my key", "a b", "c d", `x"y`}; !reflect.DeepEqual(got, want) {
		t.Fatalf("got %q", got)
	}
	if _, err := SplitShellWords(`echo "open`); err == nil {
		t.Fatal("an open quote was taken")
	}
}

func TestReadFDAndParseKeyConfig(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("descriptors are Unix")
	}
	raw, err := ReadFD(pipeFD(t, `{"data":"AAAA","fingerprint":"x"}`))
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := ParseKeyConfig(raw)
	if err != nil || cfg.Data != "AAAA" {
		t.Fatalf("%v %v", cfg, err)
	}
	if _, err := ParseKeyConfig([]byte(`{}`)); err == nil {
		t.Fatal("a key without data was taken")
	}
}
