package client

import (
	"bytes"
	"encoding/json"
	"errors"
	"github.com/google/uuid"
	data2 "golang/migtunnel-client/data"
	"golang/migtunnel-client/db"
	"golang/migtunnel-client/tunnels"
	"golang/migtunnel-client/util"
	"log"
	"net"
	"net/http"
	"strconv"
	"strings"
)

type Client struct {
	ClientConfig data2.ClientConfig
	Db           db.LocalDb
}

func NewClient(clientConfig data2.ClientConfig, db db.LocalDb) Client {
	client := Client{
		ClientConfig: clientConfig,
		Db:           db,
	}
	return client
}

func NewMemClient(clientConfig data2.ClientConfig) Client {
	client := Client{
		ClientConfig: clientConfig,
	}
	return client
}

func (client *Client) GetClientConfig() data2.ClientConfig {
	return client.ClientConfig
}

func (c *Client) replay(writer http.ResponseWriter, request *http.Request) {
	requestId, err := requestIdFromPath(request.URL.Path)
	if err != nil {
		http.Error(writer, "Please pass a request id in the url /replay/<id>", http.StatusBadRequest)
		return
	}
	data, err := c.Db.Get(requestId)
	if err != nil {
		http.Error(writer, "Could not find request "+err.Error(), http.StatusNotFound)
		return
	}
	localConn, err := createLocalConnection(tunnels.LocalServer{
		ServerFqdn: "",
		Port:       data.LocalPort,
		Tls:        false,
	})
	if err != nil {
		http.Error(writer, "Could not connect to local server "+err.Error(), http.StatusInternalServerError)
		return
	}
	defer localConn.Close()
	log.Println("Writing data to local Connection")
	tunnelProcessor := util.NewTeeReader(uuid.New().String(),
		&util.FakeConn{Reader: *bytes.NewReader(data.RequestData)}, localConn, c.Db, true,
		tunnels.LocalServer{
			ServerFqdn: "",
			Port:       data.LocalPort,
			Tls:        false,
		})
	done := make(chan struct{})
	go func() {
		defer close(done)
		if err := tunnelProcessor.TunnelToLocal(); err != nil && !strings.Contains(err.Error(), "use of closed") {
			log.Println("Error reading from tunnel ", err.Error())
		}
	}()
	if err := tunnelProcessor.LocalToTunnel(); err != nil && !strings.Contains(err.Error(), "use of closed") {
		log.Println("Error writing to tunnel ", err.Error())
	}
	log.Println("Finished Writing data to tunnel")
	<-done
}

// adminAddr is the address the admin server listens on. It can register
// tunnels and replay captured requests against local servers, so it is only
// reachable from this machine.
func (client *Client) adminAddr() string {
	return net.JoinHostPort("127.0.0.1", strconv.Itoa(int(client.ClientConfig.AdminPort)))
}

// ListenAdminServer binds the admin port and returns right away, so a port
// that is already taken is reported at startup instead of from a goroutine.
func (client *Client) ListenAdminServer() (net.Listener, error) {
	return net.Listen("tcp", client.adminAddr())
}

func (client *Client) StartAdminServer(listener net.Listener) error {
	log.Println("Starting admin server on", listener.Addr())
	mux := http.NewServeMux()
	mux.HandleFunc("/list", client.listHandler)
	mux.HandleFunc("/register", registerTunnelHandler)
	mux.HandleFunc("/all", func(writer http.ResponseWriter, request *http.Request) {
		start, _ := strconv.ParseInt(request.URL.Query().Get("start"), 10, 64)
		limit, _ := strconv.ParseInt(request.URL.Query().Get("limit"), 10, 32)
		data, err := client.Db.ListWithoutData(start, int(limit))
		if err != nil {
			http.Error(writer, err.Error(), http.StatusInternalServerError)
			return
		}
		writer.Header().Set("Content-Type", "application/json")
		if err := json.NewEncoder(writer).Encode(data); err != nil {
			log.Println("Could not write response", err)
		}
	})
	mux.HandleFunc("/replay/", client.replay)
	mux.HandleFunc("/request/", func(writer http.ResponseWriter, request *http.Request) {
		parts := strings.Split(request.URL.Path, "/")
		requestId, err := requestIdFromPath(request.URL.Path)
		if err != nil {
			http.Error(writer, "Please pass a request id in the url /request/<id>/requestData", http.StatusBadRequest)
			return
		}
		if len(parts) < 4 {
			http.Error(writer, "Please pass either requestData or responseData in the url", http.StatusBadRequest)
			return
		}
		data, err := client.Db.Get(requestId)
		if err != nil {
			http.Error(writer, "Could not find request "+err.Error(), http.StatusNotFound)
			return
		}
		if parts[3] == "requestData" {
			writer.Write(data.RequestData)
		} else if parts[3] == "responseData" {
			writer.Write(data.ResponseData)
		} else {
			http.Error(writer, "Unknown option "+parts[3]+", pass either requestData or responseData", http.StatusBadRequest)
		}
	})
	fs := http.FileServer(http.Dir("./migtunnel-client/client/ui/"))
	mux.Handle("/ui", http.StripPrefix("/ui", fs))

	return http.Serve(listener, mux)
}

// requestIdFromPath reads the numeric id that follows the first path segment,
// as in /replay/123 or /request/123/requestData.
func requestIdFromPath(path string) (int64, error) {
	parts := strings.Split(path, "/")
	if len(parts) < 3 {
		return 0, errors.New("request id missing from path " + path)
	}
	return strconv.ParseInt(parts[2], 10, 64)
}

func registerTunnelHandler(writer http.ResponseWriter, request *http.Request) {
	dec := json.NewDecoder(request.Body)
	message := &data2.TunnelCreateRequest{}
	err := dec.Decode(message)
	if err != nil {
		http.Error(writer, "Could not read request payload", http.StatusBadRequest)
		return
	}
	if message.HostName == "" || message.LocalServerPort == 0 {
		http.Error(writer, "HostName and a non zero LocalServerPort are required", http.StatusBadRequest)
		return
	}
	err = tunnels.RegisterTunnel(*message)
	if err != nil {
		http.Error(writer, "Could not register tunnel "+err.Error(), http.StatusBadRequest)
		return
	}
	writer.WriteHeader(http.StatusOK)
}

func (client *Client) listHandler(writer http.ResponseWriter, request *http.Request) {
	var listOfTunnels []data2.TunnelCreateRequest
	for _, tunnel := range tunnels.ListRegisteredTunnels() {
		listOfTunnels = append(listOfTunnels, data2.TunnelCreateRequest{
			HostName:        tunnel.HostName,
			LocalServerPort: tunnel.Server.Port,
			Tls:             tunnel.Server.Tls,
			TlsServerFQDN:   tunnel.Server.ServerFqdn,
		})
	}
	writer.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(writer).Encode(listOfTunnels); err != nil {
		log.Println("Could not write response", err)
	}
}
