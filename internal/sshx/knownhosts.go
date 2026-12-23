package sshx

import (
	"os"
	"os/exec"
	"strconv"
	"strings"

	"github.com/imdake/ssh2/internal/store"
)

// CopyKnownKey reuses a host key the user accepted earlier under the plain
// address, so an imported host does not ask again.
func (c *Client) CopyKnownKey(db *store.DB, h *store.Host) error {
	file := c.knownHosts(h.Name)
	if file == "" || exec.Command("ssh-keygen", "-F", knownName(h), "-f", file).Run() == nil {
		return nil
	}
	addr := h.Addr
	if p := db.Port(h); p != 22 {
		addr = "[" + addr + "]:" + strconv.Itoa(p)
	}
	out, err := exec.Command("ssh-keygen", "-F", addr, "-f", file).Output()
	if err != nil {
		return nil // never connected before
	}
	var add strings.Builder
	for _, l := range strings.Split(string(out), "\n") {
		if f := strings.Fields(l); len(f) >= 3 && !strings.HasPrefix(l, "#") && !strings.HasPrefix(l, "@") {
			add.WriteString(knownName(h) + " " + f[1] + " " + f[2] + "\n")
		}
	}
	f, err := os.OpenFile(file, os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = f.WriteString(add.String())
	return err
}
