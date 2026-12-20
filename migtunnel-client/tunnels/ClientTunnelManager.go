package tunnels

import (
	"errors"
	"golang/migtunnel-client/data"
	"golang/proto"
	"log"
	"strings"
	"sync"
)

var controlConnections = sync.Map{}

var registeredTunnels = sync.Map{}

const controlConnectionKey = "Main"

const domainSuffix = ".migtunnel.net"

type LocalServer struct {
	ServerFqdn string
	Port       int16
	Tls        bool
}

// RegisteredTunnel is a host name and the local server its traffic goes to.
type RegisteredTunnel struct {
	HostName string
	Server   LocalServer
}

type registeredTunnel struct {
	hostName string
	server   LocalServer
}

// normalizeHost makes a host name usable as a lookup key. Host names are case
// insensitive and the server may send one with a port attached.
func normalizeHost(hostName string) string {
	hostName = strings.ToLower(strings.TrimSpace(hostName))
	if i := strings.LastIndex(hostName, ":"); i != -1 && !strings.Contains(hostName[i:], "]") {
		hostName = hostName[:i]
	}
	return hostName
}

// tunnelKey is the map key for a host. It accepts either a bare host name or a
// full one ending in migtunnel.net, since the server sends the full name.
func tunnelKey(hostName string) string {
	hostName = normalizeHost(hostName)
	if !strings.HasSuffix(hostName, domainSuffix) {
		hostName += domainSuffix
	}
	return hostName
}

// ListRegisteredTunnels returns every tunnel registered by this client.
func ListRegisteredTunnels() []RegisteredTunnel {
	var list []RegisteredTunnel
	registeredTunnels.Range(func(key, value any) bool {
		tunnel := value.(registeredTunnel)
		list = append(list, RegisteredTunnel{HostName: tunnel.hostName, Server: tunnel.server})
		return true
	})
	return list
}

func SaveControlConnection(stream *proto.MessageStream) {
	log.Println("Saving Control Connection")
	controlConnections.Store(controlConnectionKey, stream)
}

func GetControlConnection() (*proto.MessageStream, bool) {
	if stream, ok := controlConnections.Load(controlConnectionKey); ok {
		return stream.(*proto.MessageStream), true
	}
	log.Println("Control Connection not found in the map")
	return nil, false
}

// RegisterTunnel announces a tunnel to the server and remembers which local
// server receives its traffic.
func RegisterTunnel(request data.TunnelCreateRequest) error {
	stream, ok := GetControlConnection()
	if !ok {
		return errors.New("Control Connection not found , will not be creating tunnel")
	}
	if err := stream.SendMessage(proto.NewMessage(request.HostName, "Random", "register", []byte("register"))); err != nil {
		return errors.New("Could not send register request to server " + err.Error())
	}
	registeredTunnels.Store(tunnelKey(request.HostName), registeredTunnel{
		hostName: request.HostName,
		server: LocalServer{
			ServerFqdn: request.TlsServerFQDN,
			Port:       request.LocalServerPort,
			Tls:        request.Tls,
		},
	})
	return nil
}

// ReRegisterTunnels announces every known tunnel again. The server drops a
// client's tunnels when its control connection is lost, so they are sent again
// on each reconnect.
func ReRegisterTunnels() {
	for _, tunnel := range ListRegisteredTunnels() {
		err := RegisterTunnel(data.TunnelCreateRequest{
			HostName:        tunnel.HostName,
			LocalServerPort: tunnel.Server.Port,
			Tls:             tunnel.Server.Tls,
			TlsServerFQDN:   tunnel.Server.ServerFqdn,
		})
		if err != nil {
			log.Println("Could not re-register tunnel", tunnel.HostName, err)
		}
	}
}

// GetLocalServer returns the local server registered for a host name.
func GetLocalServer(hostName string) (LocalServer, bool) {
	value, ok := registeredTunnels.Load(tunnelKey(hostName))
	if !ok {
		return LocalServer{}, false
	}
	return value.(registeredTunnel).server, true
}
