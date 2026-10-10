package relay

import (
	"net/http"
	"time"

	"github.com/gorilla/websocket"
)

const (
	writeWait      = 10 * time.Second
	pongWait       = 70 * time.Second
	pingPeriod     = 30 * time.Second
	maxMessageSize = 1 << 20
)

// socketConn adapts gorilla's websocket to the hub's Conn interface and adds
// the keepalive discipline that keeps NAT/proxy paths from silently dying.
type socketConn struct {
	socket *websocket.Conn
}

func NewSocketConn(socket *websocket.Conn) Conn {
	socket.SetReadLimit(maxMessageSize)
	_ = socket.SetReadDeadline(time.Now().Add(pongWait))
	socket.SetPongHandler(func(string) error {
		return socket.SetReadDeadline(time.Now().Add(pongWait))
	})
	return &socketConn{socket: socket}
}

func (c *socketConn) WriteJSON(value any) error {
	if err := c.socket.SetWriteDeadline(time.Now().Add(writeWait)); err != nil {
		return err
	}
	return c.socket.WriteJSON(value)
}

func (c *socketConn) ReadJSON(target any) error {
	return c.socket.ReadJSON(target)
}

func (c *socketConn) Close() error {
	return c.socket.Close()
}

// Keepalive pings the peer so dead connections are detected promptly.
func Keepalive(socket *websocket.Conn, done <-chan struct{}) {
	ticker := time.NewTicker(pingPeriod)
	defer ticker.Stop()
	for {
		select {
		case <-done:
			return
		case <-ticker.C:
			_ = socket.SetWriteDeadline(time.Now().Add(writeWait))
			if err := socket.WriteMessage(websocket.PingMessage, nil); err != nil {
				return
			}
		}
	}
}

// Upgrader builds a websocket upgrader restricted to the configured origins.
// An empty list means same-origin only, which is the safe default behind nginx.
func Upgrader(allowedOrigins []string) *websocket.Upgrader {
	index := make(map[string]bool, len(allowedOrigins))
	for _, origin := range allowedOrigins {
		index[trimTrailingSlash(origin)] = true
	}
	return &websocket.Upgrader{
		ReadBufferSize:  4096,
		WriteBufferSize: 4096,
		CheckOrigin: func(r *http.Request) bool {
			origin := trimTrailingSlash(r.Header.Get("Origin"))
			if origin == "" {
				return true
			}
			if index[origin] {
				return true
			}
			// Same-origin requests always pass, covering nginx deployments and
			// the packaged desktop client.
			scheme := "http"
			if r.TLS != nil {
				scheme = "https"
			}
			return origin == scheme+"://"+r.Host
		},
	}
}

func trimTrailingSlash(value string) string {
	for len(value) > 0 && value[len(value)-1] == '/' {
		value = value[:len(value)-1]
	}
	return value
}

// NewMember builds a hub member bound to a live socket.
func NewMember(key string, seat int, name, avatar string, isGuest, isSpectator bool, conn Conn) *Member {
	return &Member{
		Key:         key,
		Seat:        seat,
		Name:        name,
		Avatar:      avatar,
		IsGuest:     isGuest,
		IsSpectator: isSpectator,
		conn:        conn,
	}
}
