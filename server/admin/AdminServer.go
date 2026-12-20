package admin

import (
	control_manager "golang/server/control"
	"golang/server/tunnel-manager"
	"log"
	"net/http"
	"strconv"
)

type Server struct {
	TunnelManger   *tunnel_manager.TunnelManager
	ControlManager *control_manager.ControlManager
	Port           int
}

func (s *Server) Start() {
	// A private mux keeps these handlers off http.DefaultServeMux, which the
	// metrics endpoint in main is registered on.
	mux := http.NewServeMux()
	mux.HandleFunc("/tunnels", s.listTunnels)
	mux.HandleFunc("/control", func(writer http.ResponseWriter, request *http.Request) {
		_, err := writer.Write([]byte(s.ControlManager.ListAllConnectionsAsString()))
		if err != nil {
			log.Println("Failed to list control connections", err)
		}
	})

	addr := ":" + strconv.Itoa(s.Port)
	log.Println("Starting admin server on", addr)
	err := http.ListenAndServe(addr, mux)
	if err != nil {
		log.Printf("Could not start admin server on %s error=%s\n", addr, err)
		panic(err)
	}
}

func (s *Server) listTunnels(writer http.ResponseWriter, request *http.Request) {
	_, err := writer.Write([]byte(s.TunnelManger.ListAllConnectionsAsString()))
	if err != nil {
		log.Println("Failed to list tunnels", err)
	}
}
