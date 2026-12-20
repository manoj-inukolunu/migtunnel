package tunnel

import (
	"crypto/tls"
	"errors"
	"golang/proto"
	tunnelmanager "golang/server/tunnel-manager"
	"log"
	"net"
	"strconv"
)

type Server struct {
	Port          int
	UseTls        bool
	TlsConfig     *tls.Config
	TunnelManager *tunnelmanager.TunnelManager
}

// Listen binds the tunnel port, with or without TLS.
func (s *Server) Listen() (net.Listener, error) {
	addr := ":" + strconv.Itoa(s.Port)
	if s.UseTls {
		log.Println("Starting tls client tunnel server on port=", s.Port)
		return tls.Listen("tcp", addr, s.TlsConfig)
	}
	log.Println("Starting Non TLS Client Tunnel Server on port=", s.Port)
	return net.Listen("tcp", addr)
}

// Serve accepts tunnel connections until the listener is closed.
func (s *Server) Serve(listener net.Listener) {
	defer listener.Close()
	for {
		conn, err := listener.Accept()
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				return
			}
			log.Println("Failed to accept tunnel connection ", err.Error())
			continue
		}
		go s.handleClientTunnelServerConnection(conn)
	}
}

func (s *Server) Start() {
	go func() {
		listener, err := s.Listen()
		if err != nil {
			log.Println("Could not start client tunnel server", err)
			return
		}
		s.Serve(listener)
	}()
}

// handleClientTunnelServerConnection reads the single message that opens a
// tunnel and then hands the connection to the HTTP handler waiting for it.
func (s *Server) handleClientTunnelServerConnection(conn net.Conn) {
	message, tunnelConn, err := proto.ReceiveMessageThenRaw(conn)
	if err != nil {
		log.Println("Failed to receive message from tunnel connection", err)
		conn.Close()
		return
	}

	if message.MessageType != "init-request" {
		log.Println("Initial message from tunnel connection should be of type `init-request` found message ", message)
		conn.Close()
		return
	}

	log.Println("Creating a new Tunnel", message.TunnelId)
	s.TunnelManager.SaveTunnelConnection(message.TunnelId, tunnelConn)

	// Wake the HTTP handler that is waiting for this tunnel connection.
	if !s.TunnelManager.SignalHttpServer(message.TunnelId) {
		log.Println("No request is waiting for tunnel", message.TunnelId, "closing connection")
		s.TunnelManager.RemoveTunnelConnection(message.TunnelId)
	}
}
