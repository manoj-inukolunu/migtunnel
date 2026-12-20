package client

import (
	"crypto/tls"
	"errors"
	log "github.com/sirupsen/logrus"
	"golang/common"
	"golang/migtunnel-client/db"
	"golang/migtunnel-client/tunnels"
	"golang/migtunnel-client/util"
	"golang/proto"
	"net"
	"strconv"
)

const (
	TunnelPort  = 2121
	ControlPort = 9999
)

// InsecureSkipVerify turns off certificate checks on the connections to the
// migtunnel server. Leave it false: the server presents a certificate for
// migtunnel.net and verifying it is what stops anyone else from reading or
// changing tunnelled traffic in transit.
var InsecureSkipVerify = false

// StartControlConnection connects to the server and serves tunnel requests
// until the connection is lost. It returns an error instead of panicking so
// the supervisor can restart it with backoff, which reconnects the client.
func (client *Client) StartControlConnection(localDb db.LocalDb, isLocal bool) error {
	log.Infoln("Starting Control connection")
	conn, err := getControlConnection(isLocal)
	if err != nil {
		return errors.New("could not establish control connection: " + err.Error())
	}
	stream := proto.NewMessageStream(conn)
	tunnels.SaveControlConnection(stream)
	tunnels.ReRegisterTunnels()

	for {
		message, err := stream.ReceiveMessage()
		if err != nil {
			if proto.IsClosed(err) {
				return errors.New("server closed control connection")
			}
			return errors.New("error on control connection: " + err.Error())
		}
		log.Debugf("Received Message = %s", message)
		if message.MessageType == "init-request" {
			go HandleIncomingRequest(message, isLocal)
		}
	}
}

// HandleIncomingRequest opens a tunnel connection for a request from the
// server and copies data between it and the local server.
func HandleIncomingRequest(message *proto.Message, isLocal bool) {
	tunnelConn, err := createNewTunnel(message, isLocal)
	if err != nil {
		log.Errorf("Could not open tunnel connection for request %s: %s\n", message.TunnelId, err.Error())
		return
	}

	localServer, ok := tunnels.GetLocalServer(message.HostName)
	if !ok {
		log.Errorf("No tunnel is registered for host %s\n", message.HostName)
		tunnelConn.Close()
		return
	}

	localConn, err := createLocalConnection(localServer)
	if err != nil {
		log.Errorf("Could not connect to local server on port %d "+
			"Please check if server is running. Error: %s\n", localServer.Port, err.Error())
		tunnelConn.Close()
		return
	}
	log.Infoln("Created Local Connection ", localConn.RemoteAddr())
	pipe(tunnelConn, localConn)
}

// pipe copies data in both directions until the local server closes its side,
// then closes both connections.
func pipe(tunnelConn net.Conn, localConn net.Conn) {
	tunnelToLocal := common.TeeTunnel{Src: tunnelConn, Dst: localConn}
	localToTunnel := common.TeeTunnel{Src: localConn, Dst: tunnelConn}

	go func() {
		log.Infoln("Copying data from tunnel to local server")
		if err := tunnelToLocal.CopySrcToDest(); err != nil && !proto.IsClosed(err) {
			log.Errorln("Error copying from tunnel to local ", err.Error())
		}
	}()

	log.Infoln("Copying data from local server to tunnel")
	if err := localToTunnel.CopySrcToDest(); err != nil && !proto.IsClosed(err) {
		log.Errorln("Error copying from local to tunnel ", err.Error())
	}

	// Closing both ends unblocks the tunnel-to-local copy if it is still running.
	localConn.Close()
	tunnelConn.Close()
	log.Infoln("Finished handling request")
}

func getControlConnection(isLocal bool) (net.Conn, error) {
	if isLocal {
		return net.Dial("tcp", util.GetRemoteUrl(isLocal, ControlPort))
	}
	return tls.Dial("tcp", util.GetRemoteUrl(isLocal, ControlPort), serverTlsConfig())
}

func createNewTunnel(message *proto.Message, isLocal bool) (net.Conn, error) {
	conn, err := createTunnelConnection(isLocal)
	if err != nil {
		return nil, errors.New("could not connect to the tunnel server: " + err.Error())
	}
	if err := proto.NewMessageStream(conn).SendMessage(message); err != nil {
		conn.Close()
		return nil, errors.New("could not send init-request on the tunnel connection: " + err.Error())
	}
	return conn, nil
}

func createTunnelConnection(isLocal bool) (net.Conn, error) {
	if isLocal {
		return net.Dial("tcp", util.GetRemoteUrl(isLocal, TunnelPort))
	}
	return tls.Dial("tcp", util.GetRemoteUrl(isLocal, TunnelPort), serverTlsConfig())
}

// serverTlsConfig is the TLS configuration for connections to the server.
func serverTlsConfig() *tls.Config {
	return &tls.Config{InsecureSkipVerify: InsecureSkipVerify} //nolint:gosec // opt-in via --insecure
}

func createLocalConnection(server tunnels.LocalServer) (net.Conn, error) {
	if server.Tls {
		// Local TLS servers normally use a self-signed certificate, so the
		// certificate is not verified for them.
		conf := &tls.Config{InsecureSkipVerify: true} //nolint:gosec
		return tls.Dial("tcp", server.ServerFqdn+":"+strconv.Itoa(int(server.Port)), conf)
	}
	return net.Dial("tcp", "localhost:"+strconv.Itoa(int(server.Port)))
}
