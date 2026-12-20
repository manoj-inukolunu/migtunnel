package http

import (
	"errors"
	"github.com/google/uuid"
	"github.com/inconshreveable/go-vhost"
	"golang/common"
	"golang/proto"
	"golang/server/control"
	"golang/server/tunnel-manager"
	"golang/util"
	"log"
	"net"
	"strconv"
	"time"
)

// tunnelConnectTimeout is how long a request waits for the client to open its
// tunnel connection before the request is dropped.
var tunnelConnectTimeout = 10 * time.Second

type Server struct {
	Port           int
	ControlManager *control.ControlManager
	TunnelManager  *tunnel_manager.TunnelManager
}

// Listen binds the public port.
func (s *Server) Listen() (net.Listener, error) {
	return net.Listen("tcp", "localhost:"+strconv.Itoa(s.Port))
}

// Serve accepts public connections until the listener is closed.
func (s *Server) Serve(listener net.Listener) {
	log.Println("Starting Http Server on", listener.Addr())
	for {
		conn, err := listener.Accept()
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				return
			}
			log.Println("Error accepting connection " + err.Error())
			continue
		}
		id := uuid.New().String()
		util.LogWithPrefix(id, "Received connection from "+conn.RemoteAddr().String())
		go s.handleIncomingHttpRequest(conn, id)
	}
}

func (s *Server) Start() {
	listener, err := s.Listen()
	if err != nil {
		log.Println("Could not start http server", err)
		return
	}
	s.Serve(listener)
}

func (s *Server) handleIncomingHttpRequest(conn net.Conn, id string) {
	vhostConn, err := vhost.HTTP(conn)
	if err != nil {
		// Without this return vhostConn is nil and the next line would panic,
		// taking the whole server down.
		util.LogWithPrefix(id, "Not a valid client connection "+err.Error())
		conn.Close()
		return
	}
	host := vhostConn.Host()
	util.LogWithPrefix(id, "Request for host "+host)

	// Register the signal before asking the client for a tunnel. The tunnel
	// connection can otherwise arrive first and find nobody to wake.
	signal := make(chan struct{})
	if !s.TunnelManager.SetHttpServerChannel(id, signal) {
		util.LogWithPrefix(id, "A request with this tunnel id is already in progress")
		conn.Close()
		return
	}

	if err := s.ControlManager.SendMessage(*proto.NewMessage(host, id, "init-request", []byte(id))); err != nil {
		util.LogWithPrefix(id, err.Error())
		s.TunnelManager.RemoveHttpServerChannel(id)
		conn.Close()
		return
	}

	select {
	case <-signal:
	case <-time.After(tunnelConnectTimeout):
		util.LogWithPrefix(id, "Timed out waiting for the client to open the tunnel")
		s.TunnelManager.RemoveHttpServerChannel(id)
		s.TunnelManager.RemoveTunnelConnection(id)
		conn.Close()
		return
	}

	clientConn, ok := s.TunnelManager.GetTunnelConnection(id)
	if !ok {
		util.LogWithPrefix(id, "Tunnel connection is missing for tunnelId="+id)
		conn.Close()
		return
	}
	util.LogWithPrefix(id, "Found Connection for tunnelId="+id)
	s.pipe(id, vhostConn, clientConn)
}

// pipe copies data between the public connection and the client's tunnel
// connection until the client side closes, then closes both and cleans up.
func (s *Server) pipe(id string, publicConn net.Conn, clientConn net.Conn) {
	requestToClient := common.TeeTunnel{Src: publicConn, Dst: clientConn}
	clientToServer := common.TeeTunnel{Src: clientConn, Dst: publicConn}

	go func() {
		if err := requestToClient.CopySrcToDest(); err != nil && !proto.IsClosed(err) {
			util.LogWithPrefix(id, "Failed to copy data from http to client "+err.Error())
		}
	}()

	err := clientToServer.CopySrcToDest()
	if err != nil && !proto.IsClosed(err) {
		util.LogWithPrefix(id, "Failed to copy data from client to http "+err.Error())
	}
	util.LogWithPrefix(id, "Copy Done")

	// Closing both ends unblocks the request direction if it is still running.
	publicConn.Close()
	clientConn.Close()
	s.TunnelManager.RemoveHttpServerChannel(id)
	s.TunnelManager.RemoveTunnelConnection(id)
}
