package sshx

import (
	"io"
	"net"
	"strconv"
	"sync"
	"time"

	"github.com/imdake/ssh2/internal/store"
)

const (
	statusFile  = "status.json"
	statusFresh = 5 * time.Minute
)

// Status tells whether an SSH server answered on the port.
type Status struct {
	Online bool  `json:"online"`
	At     int64 `json:"at"`
}

// CheckStatus tests hosts that can be reached directly. Hosts behind a jump
// host are left out: testing them would need a login. Recent results are reused
// unless force is set.
func (c *Client) CheckStatus(db *store.DB, force bool) map[string]Status {
	all := map[string]Status{}
	c.paths().ReadState(statusFile, &all)
	result := map[string]Status{}
	var mu sync.Mutex
	var wg sync.WaitGroup
	slots := make(chan struct{}, 20)
	for _, h := range db.Hosts {
		if db.Jump(h) != "" || h.Addr == "" {
			continue
		}
		if old, ok := all[h.ID]; ok && !force && time.Since(time.Unix(old.At, 0)) < statusFresh {
			result[h.ID] = old
			continue
		}
		wg.Add(1)
		addr := net.JoinHostPort(h.Addr, strconv.Itoa(db.Port(h)))
		go func() {
			defer wg.Done()
			slots <- struct{}{}
			defer func() { <-slots }()
			conn, err := net.DialTimeout("tcp", addr, 3*time.Second)
			if err == nil {
				// A proxy may accept any connection, so wait for the greeting.
				conn.SetDeadline(time.Now().Add(3 * time.Second))
				hello := make([]byte, 4)
				if _, err = io.ReadFull(conn, hello); err == nil && string(hello) != "SSH-" {
					err = io.ErrUnexpectedEOF
				}
				conn.Close()
			}
			mu.Lock()
			result[h.ID] = Status{err == nil, time.Now().Unix()}
			mu.Unlock()
		}()
	}
	wg.Wait()
	_ = c.paths().WriteState(statusFile, result)
	return result
}
