package api

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"strconv"

	"github.com/coder/websocket"

	"github.com/virtdock/virtdock/internal/node"
	"github.com/virtdock/virtdock/internal/transport"
)

func (s *statusWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	if h, ok := s.ResponseWriter.(http.Hijacker); ok {
		return h.Hijack()
	}
	return nil, nil, errors.New("hijack not supported")
}

// handleTerminal bridges a WebSocket to a PTY shell on the node.
func (s *Server) handleTerminal(w http.ResponseWriter, r *http.Request, n *node.Node) {
	s.bridgePTY(w, r, n, func(ctx context.Context, cols, rows int) (transport.Shell, error) {
		return n.Shell(ctx, cols, rows)
	}, "a terminal on "+n.Config().Name)
}

// handleSerial bridges a WebSocket to the serial console of a VM.
func (s *Server) handleSerial(w http.ResponseWriter, r *http.Request, n *node.Node) {
	name := r.PathValue("name")
	s.bridgePTY(w, r, n, func(ctx context.Context, cols, rows int) (transport.Shell, error) {
		return n.Console(ctx, name, cols, rows)
	}, "the serial console of "+name)
}

// bridgePTY connects a WebSocket to a PTY.
// Protocol: binary messages carry terminal data in both directions; text
// messages from the client are JSON control frames: {"type":"resize","cols":N,"rows":N}.
// The websocket library rejects cross-origin upgrades by default.
func (s *Server) bridgePTY(w http.ResponseWriter, r *http.Request, n *node.Node, open func(context.Context, int, int) (transport.Shell, error), what string) {
	cols, _ := strconv.Atoi(r.URL.Query().Get("cols"))
	rows, _ := strconv.Atoi(r.URL.Query().Get("rows"))
	if cols <= 0 || cols > 1000 {
		cols = 80
	}
	if rows <= 0 || rows > 500 {
		rows = 24
	}
	c, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	defer c.CloseNow()
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()

	sh, err := open(ctx, cols, rows)
	if err != nil {
		_ = c.Write(ctx, websocket.MessageBinary, []byte(fmt.Sprintf("\r\n\x1b[31mCould not open %s: %v\x1b[0m\r\n", what, err)))
		c.Close(websocket.StatusInternalError, "open failed")
		return
	}
	defer sh.Close()
	s.bus.Log("info", n.ID(), "virtdock", fmt.Sprintf("%s opened %s", userName(r), what))
	slog.Info("pty opened", "node", n.ID(), "what", what, "user", userName(r))

	// shell -> websocket
	go func() {
		defer cancel()
		buf := make([]byte, 32*1024)
		for {
			k, err := sh.Read(buf)
			if k > 0 {
				if werr := c.Write(ctx, websocket.MessageBinary, buf[:k]); werr != nil {
					return
				}
			}
			if err != nil {
				c.Close(websocket.StatusNormalClosure, "shell exited")
				return
			}
		}
	}()

	// websocket -> shell
	for {
		typ, data, err := c.Read(ctx)
		if err != nil {
			return
		}
		if typ == websocket.MessageText {
			var ctl struct {
				Type       string
				Cols, Rows int
			}
			if json.Unmarshal(data, &ctl) == nil && ctl.Type == "resize" && ctl.Cols > 0 && ctl.Rows > 0 {
				_ = sh.Resize(ctl.Cols, ctl.Rows)
			}
			continue
		}
		if _, err := sh.Write(data); err != nil {
			return
		}
	}
}
