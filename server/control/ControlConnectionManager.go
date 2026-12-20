package control

import (
	"crypto/tls"
	"errors"
	"golang/proto"
	"log"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

const domainSuffix = ".migtunnel.net"

type ControlManager struct {
	mu                 sync.RWMutex
	controlConnections map[string]*proto.MessageStream
	ControlServerPort  int
	ServerTlsConfig    *tls.Config
	UseTLS             bool
	// HeartbeatUrl is pinged once a minute when set. Leave it empty to disable.
	HeartbeatUrl string
}

func NewControlManager(port int, useTLS bool, tlsConfig *tls.Config, heartbeatUrl string) *ControlManager {
	return &ControlManager{
		controlConnections: make(map[string]*proto.MessageStream),
		ControlServerPort:  port,
		UseTLS:             useTLS,
		ServerTlsConfig:    tlsConfig,
		HeartbeatUrl:       heartbeatUrl,
	}
}

// NormalizeHost makes a Host header value usable as a lookup key. Host names
// are case insensitive and the header may carry a port.
func NormalizeHost(host string) string {
	host = strings.ToLower(strings.TrimSpace(host))
	if i := strings.LastIndex(host, ":"); i != -1 && !strings.Contains(host[i:], "]") {
		host = host[:i]
	}
	return host
}

func (a *ControlManager) CheckConnections() {
	log.Println("Init for ControlServer called")
	ticker := time.NewTicker(15 * time.Second)
	go func() {
		for range ticker.C {
			a.pingAll()
		}
	}()
}

// pingAll pings every control connection and drops the ones that are dead.
func (a *ControlManager) pingAll() {
	a.mu.RLock()
	targets := make(map[string]*proto.MessageStream, len(a.controlConnections))
	for hostName, stream := range a.controlConnections {
		targets[hostName] = stream
	}
	a.mu.RUnlock()

	for hostName, stream := range targets {
		if err := stream.SendMessage(proto.PingMessage()); err != nil {
			log.Printf("Could not send ping to hostName=%s, error=%s, will be closing connection\n", hostName, err)
			a.removeControlConnection(hostName, stream)
		}
	}
}

// Listen binds the control server port.
func (c *ControlManager) Listen() (net.Listener, error) {
	log.Println("Starting Control  server on port=", c.ControlServerPort)
	addr := ":" + strconv.Itoa(c.ControlServerPort)
	if c.UseTLS {
		log.Println("Using TLS to create client control server")
		return tls.Listen("tcp", addr, c.ServerTlsConfig)
	}
	return net.Listen("tcp", addr)
}

// Serve accepts control connections until the listener is closed.
func (c *ControlManager) Serve(listener net.Listener) {
	defer listener.Close()
	for {
		conn, err := listener.Accept()
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				return
			}
			log.Printf("Could not accept connection error=%s\n", err.Error())
			continue
		}
		log.Printf("Received Connection from %s \n", conn.RemoteAddr())
		go c.handleControlConnection(proto.NewMessageStream(conn))
	}
}

func (c *ControlManager) Start() {
	listener, err := c.Listen()
	if err != nil {
		log.Printf("Could not create server error=%s\n", err.Error())
		panic(err)
	}
	c.Serve(listener)
}

func (c *ControlManager) handleControlConnection(stream *proto.MessageStream) {
	conn := stream.Conn()
	registeredHost := ""
	defer func() {
		if registeredHost != "" {
			c.removeControlConnection(registeredHost, stream)
		}
		conn.Close()
	}()

	for {
		message, err := stream.ReceiveMessage()
		if err != nil {
			if !proto.IsClosed(err) {
				log.Println("Error on control connection", conn.RemoteAddr(), err)
			}
			return
		}

		if message.MessageType == "register" {
			log.Printf("Registering %s\n", message.HostName)
			registeredHost = c.saveControlConnection(message.HostName, stream)
		}

		log.Println("Received Message = " + message.MessageType + " " + message.TunnelId + " " + string(message.Data))
	}
}

func (a *ControlManager) InitCronitorHeartbeat() {
	if a.HeartbeatUrl == "" {
		return
	}
	log.Println("Starting heartbeat, ticker at 60 seconds")
	ticker := time.NewTicker(60 * time.Second)
	go func() {
		for range ticker.C {
			if _, err := http.Get(a.HeartbeatUrl); err != nil {
				log.Println("Failed to send heartbeat", err.Error())
			}
		}
	}()
}

func (a *ControlManager) ListAllConnectionsAsString() string {
	a.mu.RLock()
	defer a.mu.RUnlock()
	var s strings.Builder
	for hostName := range a.controlConnections {
		s.WriteString(hostName)
		s.WriteString("\n")
	}
	return s.String()
}

func (a *ControlManager) GetControlConnection(hostName string) (*proto.MessageStream, bool) {
	a.mu.RLock()
	defer a.mu.RUnlock()
	stream, ok := a.controlConnections[NormalizeHost(hostName)]
	return stream, ok
}

func (a *ControlManager) SendMessage(message proto.Message) error {
	controlConnection, ok := a.GetControlConnection(message.HostName)
	if !ok {
		log.Println("Control Connection not found for host=", message.HostName)
		return errors.New("Control Connection not found for host=" + message.HostName)
	}
	if err := controlConnection.SendMessage(&message); err != nil {
		log.Println("Could not send message to client connection for host", message.HostName)
		return errors.New("Could not send message to client connection for host=" + message.HostName)
	}
	return nil
}

// saveControlConnection stores the stream under the client's public host name
// and returns that key. A previous connection for the same host is closed, so
// a host has exactly one live connection.
func (a *ControlManager) saveControlConnection(hostName string, stream *proto.MessageStream) string {
	key := NormalizeHost(hostName)
	if !strings.HasSuffix(key, domainSuffix) {
		key += domainSuffix
	}
	log.Println("Saving Control Connection for host=", key)

	a.mu.Lock()
	previous, existed := a.controlConnections[key]
	a.controlConnections[key] = stream
	a.mu.Unlock()

	if existed && previous != stream {
		log.Printf("Replacing existing control connection for host=%s\n", key)
		previous.Conn().Close()
	}
	return key
}

// removeControlConnection drops the entry for hostName only if it still points
// at the given stream, so a reconnect from the same host is never clobbered.
func (a *ControlManager) removeControlConnection(hostName string, stream *proto.MessageStream) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if current, ok := a.controlConnections[hostName]; ok && current == stream {
		delete(a.controlConnections, hostName)
		_ = current.Conn().Close()
	}
}
