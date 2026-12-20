package util

import (
	"bytes"
	"encoding/json"
	"errors"
	"github.com/google/uuid"
	"golang/migtunnel-client/data"
	"io"
	"net/http"
	"strconv"
)

func GetTunnels(adminUrl string) ([]data.TunnelCreateRequest, error) {
	response, err := http.Get(adminUrl)
	if err != nil {
		return nil, err
	}
	var d []data.TunnelCreateRequest
	err = json.NewDecoder(response.Body).Decode(&d)
	if err != nil {
		return nil, err
	}
	return d, nil
}

func RegisterTunnel(adminUrl string, tunnelRegisterRequest data.TunnelCreateRequest) error {
	jsonData, err := json.Marshal(tunnelRegisterRequest)
	if err != nil {
		return err
	}
	response, err := http.Post(adminUrl, "application/json", bytes.NewBuffer(jsonData))
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(response.Body)
		return errors.New(string(body))
	}
	return nil
}

func GetRemoteUrl(isLocal bool, port int16) string {
	if isLocal {
		return "localhost:" + strconv.Itoa(int(port))
	} else {
		return uuid.New().String() + ".migtunnel.net:" + strconv.Itoa(int(port))
	}
}
