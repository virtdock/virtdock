package api

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"time"

	"github.com/coder/websocket"

	"github.com/virtdock/virtdock/internal/node"
	"github.com/virtdock/virtdock/internal/virt"
)

// handleVNC proxies a VM's VNC server to noVNC over a WebSocket. The VNC
// port is reached through the node's transport (an SSH tunnel for ssh://
// nodes), so it only needs to listen on the node's loopback interface.
func (s *Server) handleVNC(w http.ResponseWriter, r *http.Request, n *node.Node) {
	name := r.PathValue("name")
	x, err := n.Ext()
	if err != nil {
		writeError(w, err)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	dom, err := s.loadDomain(ctx, x, name, false)
	cancel()
	if err != nil {
		writeError(w, notFound(err))
		return
	}
	var addr string
	for _, g := range virt.Detail(dom).Graphics {
		if g.Type != "vnc" {
			continue
		}
		if g.Port <= 0 {
			writeError(w, fmt.Errorf("the VM is not running (no VNC port assigned)"))
			return
		}
		host := g.Listen
		if host == "" || host == "0.0.0.0" || host == "::" {
			host = "127.0.0.1"
		}
		addr = net.JoinHostPort(host, strconv.Itoa(g.Port))
		break
	}
	if addr == "" {
		writeError(w, fmt.Errorf("%s has no VNC display", name))
		return
	}
	dctx, dcancel := context.WithTimeout(r.Context(), 15*time.Second)
	conn, err := n.Transport().Dial(dctx, "tcp", addr)
	dcancel()
	if err != nil {
		writeError(w, fmt.Errorf("connect to VNC at %s: %w", addr, err))
		return
	}
	defer conn.Close()

	c, err := websocket.Accept(w, r, &websocket.AcceptOptions{Subprotocols: []string{"binary"}})
	if err != nil {
		return
	}
	defer c.CloseNow()
	c.SetReadLimit(4 << 20)
	s.bus.Log("info", n.ID(), "virtdock", fmt.Sprintf("%s opened the graphical console of %s", userName(r), name))

	wctx, wcancel := context.WithCancel(r.Context())
	defer wcancel()
	ws := websocket.NetConn(wctx, c, websocket.MessageBinary)
	done := make(chan struct{}, 2)
	go func() { _, _ = io.Copy(ws, conn); done <- struct{}{} }()
	go func() { _, _ = io.Copy(conn, ws); done <- struct{}{} }()
	<-done
}
