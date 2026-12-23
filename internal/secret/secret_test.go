package secret

import "testing"

func TestParseSecurity(t *testing.T) {
	for out, want := range map[string]string{
		"keychain: \"x\"\npassword: \"plain\"\n": "plain",
		"password: \"a\"b\"\n":                   `a"b`,
		"password: 0x68C3A9  \"h\\303\\251\"\n":  "hé",
		"password: \"0x41\"\n":                   "0x41",
	} {
		if got, err := parseSecurity(out); err != nil || got != want {
			t.Errorf("parseSecurity(%q) = %q, %v", out, got, err)
		}
	}
	if _, err := parseSecurity("password: \n"); err != ErrNotFound {
		t.Error("an empty password must count as not found")
	}
}

func TestPasswordsThatCannotBeStored(t *testing.T) {
	for _, p := range []string{"", "a\nb", "a\x00b"} {
		if err := (Memory{}).Set("web", p); err == nil {
			t.Errorf("accepted %q", p)
		}
	}
}
