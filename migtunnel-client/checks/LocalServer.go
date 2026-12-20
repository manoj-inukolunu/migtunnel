package checks

import (
	"golang/migtunnel-client/tunnels"
	"log"
	"net"
	"strconv"
	"time"
)

// CheckLocalServerPorts reports whether each registered tunnel's local server
// is accepting connections.
func CheckLocalServerPorts() {
	for _, tunnel := range tunnels.ListRegisteredTunnels() {
		port := strconv.Itoa(int(tunnel.Server.Port))
		if rawConnect("localhost", port) {
			log.Println("SUCCESS Connection to server on port", port, "successful")
		} else {
			log.Println("FAIL could not connect to server on port", port)
		}
	}
}

func rawConnect(host string, port string) bool {
	timeout := time.Second
	conn, err := net.DialTimeout("tcp", net.JoinHostPort(host, port), timeout)
	if err != nil {
		log.Println("Could not connect to port", port, err.Error())
		return false
	}
	conn.Close()
	return true
}
