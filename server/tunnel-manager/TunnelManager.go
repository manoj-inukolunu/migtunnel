package tunnel_manager

import (
	"log"
	"net"
	"strings"
	"sync"
)

// TunnelManager holds one tunnel connection and one wait signal per request.
//
// A request's HTTP handler creates its signal and waits on it. The tunnel
// server signals it once the client has opened the tunnel connection for that
// request. Every method is safe for concurrent use.
type TunnelManager struct {
	mu                 sync.RWMutex
	TunnelConnections  map[string]net.Conn
	HttpServerChannels map[string]chan struct{}
}

// The manager is handed out as a pointer. It guards its maps with a mutex, and
// a copy of the struct would get a separate mutex over the same maps.
func NewTunnelManager() *TunnelManager {
	return &TunnelManager{
		TunnelConnections:  make(map[string]net.Conn),
		HttpServerChannels: make(map[string]chan struct{}),
	}
}

// SetHttpServerChannel registers the signal a handler waits on for tunnelId.
// It reports false if a signal is already registered for that id.
func (t *TunnelManager) SetHttpServerChannel(tunnelId string, signal chan struct{}) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	if _, exists := t.HttpServerChannels[tunnelId]; exists {
		return false
	}
	t.HttpServerChannels[tunnelId] = signal
	return true
}

// SignalHttpServer wakes the handler waiting for tunnelId. It reports false
// when nobody is waiting, which means the tunnel connection arrived for a
// request that already gave up or was never made. The signal is taken out of
// the map before it is fired, so it can only ever fire once.
func (t *TunnelManager) SignalHttpServer(tunnelId string) bool {
	t.mu.Lock()
	signal, ok := t.HttpServerChannels[tunnelId]
	if ok {
		delete(t.HttpServerChannels, tunnelId)
	}
	t.mu.Unlock()
	if !ok {
		return false
	}
	close(signal)
	return true
}

// WaitingRequests is the number of requests currently waiting for the client
// to open their tunnel connection.
func (t *TunnelManager) WaitingRequests() int {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return len(t.HttpServerChannels)
}

func (t *TunnelManager) RemoveHttpServerChannel(tunnelId string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	delete(t.HttpServerChannels, tunnelId)
}

func (t *TunnelManager) RemoveTunnelConnection(tunnelId string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if conn, ok := t.TunnelConnections[tunnelId]; ok {
		delete(t.TunnelConnections, tunnelId)
		if err := conn.Close(); err != nil {
			log.Println("Tunnel connection is already closed for TunnelId=", tunnelId)
		}
	}
}

func (t *TunnelManager) GetTunnelConnection(connectionId string) (net.Conn, bool) {
	t.mu.RLock()
	defer t.mu.RUnlock()
	conn, ok := t.TunnelConnections[connectionId]
	return conn, ok
}

func (t *TunnelManager) ListAllConnectionsAsString() string {
	t.mu.RLock()
	defer t.mu.RUnlock()
	var s strings.Builder
	for key := range t.TunnelConnections {
		s.WriteString(key)
		s.WriteString("\n")
	}
	return s.String()
}

func (t *TunnelManager) SaveTunnelConnection(tunnelId string, conn net.Conn) {
	log.Println("Saving Tunnel Connection for tunnelId=", tunnelId)
	t.mu.Lock()
	defer t.mu.Unlock()
	t.TunnelConnections[tunnelId] = conn
}
