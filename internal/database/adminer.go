package database

import (
	"context"
	"fmt"
	"net/url"
	"strings"
	"sync"
	"time"
)

const DefaultAdminerIdleTimeout = 30 * time.Minute

// AdminerURL constructs the localhost Adminer URL prefilling server, username, and db name.
// By design (DB-13 security requirement), database passwords are NEVER placed in the URL.
func AdminerURL(port int, dbUser, dbName string) string {
	if port <= 0 {
		port = 8081
	}
	q := url.Values{}
	q.Set("server", "mariadb")
	if strings.TrimSpace(dbUser) != "" {
		q.Set("username", strings.TrimSpace(dbUser))
	}
	if strings.TrimSpace(dbName) != "" {
		q.Set("db", strings.TrimSpace(dbName))
	}
	return fmt.Sprintf("http://127.0.0.1:%d/?%s", port, q.Encode())
}

// AdminerIdleController automatically stops the on-demand Adminer container after IdleTimeout of inactivity (DB-13).
type AdminerIdleController struct {
	mu      sync.Mutex
	timeout time.Duration
	onIdle  func(context.Context)
	timer   *time.Timer
	closed  bool
}

// NewAdminerIdleController creates an idle auto-stop controller for on-demand Adminer.
func NewAdminerIdleController(timeout time.Duration, onIdle func(context.Context)) *AdminerIdleController {
	if timeout <= 0 {
		timeout = DefaultAdminerIdleTimeout
	}
	return &AdminerIdleController{
		timeout: timeout,
		onIdle:  onIdle,
	}
}

// Touch resets the idle auto-stop deadline whenever a user opens Adminer.
func (c *AdminerIdleController) Touch() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return
	}
	if c.timer != nil {
		c.timer.Stop()
	}
	c.timer = time.AfterFunc(c.timeout, func() {
		c.mu.Lock()
		closed := c.closed
		fn := c.onIdle
		c.mu.Unlock()
		if closed || fn == nil {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		fn(ctx)
	})
}

// Cancel stops any pending idle timer (e.g. when Adminer is manually stopped).
func (c *AdminerIdleController) Cancel() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.timer != nil {
		c.timer.Stop()
		c.timer = nil
	}
}

// Close permanently shuts down the idle controller.
func (c *AdminerIdleController) Close() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.closed = true
	if c.timer != nil {
		c.timer.Stop()
		c.timer = nil
	}
}
