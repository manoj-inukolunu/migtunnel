package http

import (
	"fmt"
	"golang/proto"
	"golang/server/control"
	"golang/server/tunnel"
	tunnelmanager "golang/server/tunnel-manager"
	"io"
	"net"
	stdhttp "net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

const testHost = "test.migtunnel.net"

const backendBody = "hello from backend"

// stack is a running tunnel server on ports the kernel assigned, with the
// manager it shares.
type stack struct {
	httpPort    int
	controlPort int
	tunnelPort  int
	tunnels     *tunnelmanager.TunnelManager
}

// startStack starts a server stack. Each port is bound before the servers are
// started and stays bound, so nothing else can take it in between.
func startStack(t *testing.T) *stack {
	t.Helper()
	httpListener := listen(t)
	controlListener := listen(t)
	tunnelListener := listen(t)

	s := &stack{
		httpPort:    listenerPort(httpListener),
		controlPort: listenerPort(controlListener),
		tunnelPort:  listenerPort(tunnelListener),
		tunnels:     tunnelmanager.NewTunnelManager(),
	}
	controlManager := control.NewControlManager(s.controlPort, false, nil, "")
	go (&Server{Port: s.httpPort, ControlManager: controlManager, TunnelManager: s.tunnels}).Serve(httpListener)
	go (&tunnel.Server{Port: s.tunnelPort, TunnelManager: s.tunnels}).Serve(tunnelListener)
	go controlManager.Serve(controlListener)
	return s
}

// listen binds a port the kernel picks and keeps it bound until the test ends.
func listen(t *testing.T) net.Listener {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	return listener
}

func listenerPort(listener net.Listener) int {
	return listener.Addr().(*net.TCPAddr).Port
}

func localAddr(port int) string {
	return net.JoinHostPort("127.0.0.1", fmt.Sprint(port))
}

// fakeClient plays the client's part of the protocol. It registers testHost
// and, unless ignore is set, opens a tunnel to backend for every request.
type fakeClient struct {
	control net.Conn
}

func newFakeClient(t *testing.T, s *stack, backend string, ignore bool) *fakeClient {
	t.Helper()
	conn, err := net.Dial("tcp", localAddr(s.controlPort))
	if err != nil {
		t.Fatal(err)
	}
	client := &fakeClient{control: conn}
	stream := proto.NewMessageStream(conn)
	if err := stream.SendMessage(proto.NewMessage("test", "register", "register", []byte("register"))); err != nil {
		t.Fatal(err)
	}
	go func() {
		for {
			message, err := stream.ReceiveMessage()
			if err != nil {
				return
			}
			if message.MessageType == "init-request" && !ignore {
				go func() {
					defer func() { recover() }()
					openTunnel(s.tunnelPort, backend, message.TunnelId)
				}()
			}
		}
	}()
	return client
}

// openTunnel opens a tunnel connection for a request and copies data between
// it and the local server, which is what the real client does.
func openTunnel(tunnelPort int, backend string, tunnelId string) {
	conn, err := net.Dial("tcp", localAddr(tunnelPort))
	if err != nil {
		return
	}
	local, err := net.Dial("tcp", backend)
	if err != nil {
		conn.Close()
		return
	}
	if err := proto.NewMessageStream(conn).SendMessage(proto.NewMessage(testHost, tunnelId, "init-request", []byte(tunnelId))); err != nil {
		conn.Close()
		local.Close()
		return
	}
	done := make(chan struct{})
	go func() {
		io.Copy(local, conn)
		local.Close()
		close(done)
	}()
	io.Copy(conn, local)
	conn.Close()
	<-done
}

func (c *fakeClient) close() {
	c.control.Close()
}

// request sends a raw HTTP request for host to the public port and returns
// everything the server sends back. A connection the server closed cleanly
// reads back with a nil error.
func request(port int, host string) (string, error) {
	conn, err := net.DialTimeout("tcp", localAddr(port), 2*time.Second)
	if err != nil {
		return "", err
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(15 * time.Second))
	if _, err := fmt.Fprintf(conn, "GET / HTTP/1.1\r\nHost: %s\r\nConnection: close\r\n\r\n", host); err != nil {
		return "", err
	}
	response, err := io.ReadAll(conn)
	return string(response), err
}

// newBackend starts a local web server standing in for the user's server.
func newBackend(t *testing.T) string {
	t.Helper()
	server := httptest.NewServer(stdhttp.HandlerFunc(func(w stdhttp.ResponseWriter, r *stdhttp.Request) {
		fmt.Fprint(w, backendBody)
	}))
	t.Cleanup(server.Close)
	return server.Listener.Addr().String()
}

func assertForwarded(t *testing.T, s *stack, host string) {
	t.Helper()
	response, err := request(s.httpPort, host)
	if err != nil {
		t.Fatalf("request for %s failed: %v", host, err)
	}
	if !strings.Contains(response, backendBody) {
		t.Fatalf("response for %s does not contain %q:\n%s", host, backendBody, response)
	}
}

func TestRequestIsForwardedThroughTheTunnel(t *testing.T) {
	s := startStack(t)
	defer newFakeClient(t, s, newBackend(t), false).close()

	assertForwarded(t, s, testHost)
}

func TestHostNamesAreMatchedCaseInsensitivelyWithoutPort(t *testing.T) {
	s := startStack(t)
	defer newFakeClient(t, s, newBackend(t), false).close()

	assertForwarded(t, s, "TEST.MIGTUNNEL.NET")
	assertForwarded(t, s, "test.migtunnel.net:443")
}

func TestConcurrentRequestsAreForwarded(t *testing.T) {
	s := startStack(t)
	defer newFakeClient(t, s, newBackend(t), false).close()

	const requests = 30
	var wg sync.WaitGroup
	errors := make(chan error, requests)
	for i := 0; i < requests; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			response, err := request(s.httpPort, testHost)
			if err == nil && !strings.Contains(response, backendBody) {
				err = fmt.Errorf("response is missing %q", backendBody)
			}
			errors <- err
		}()
	}
	wg.Wait()
	close(errors)
	for err := range errors {
		if err != nil {
			t.Error(err)
		}
	}
}

func TestGarbageOnThePublicPortDoesNotKillTheServer(t *testing.T) {
	s := startStack(t)
	defer newFakeClient(t, s, newBackend(t), false).close()

	for _, garbage := range []string{
		"this is not http\r\n\r\n",
		"\x00\x01\x02\x03",
		"\x16\x03\x01\x00\x05junk",
	} {
		conn, err := net.Dial("tcp", localAddr(s.httpPort))
		if err != nil {
			t.Fatal(err)
		}
		conn.Write([]byte(garbage))
		conn.Close()
	}

	// The server must still be serving. Before the fix a panic here took
	// the whole process down.
	assertForwarded(t, s, testHost)
}

func TestRequestForUnregisteredHostIsClosed(t *testing.T) {
	s := startStack(t)
	defer newFakeClient(t, s, newBackend(t), false).close()

	_, err := request(s.httpPort, "nobody.migtunnel.net")
	if err != nil {
		t.Fatalf("expected the connection to be closed cleanly, got %v", err)
	}
	if s.tunnels.WaitingRequests() != 0 {
		t.Fatalf("%d requests are still waiting after the request was closed", s.tunnels.WaitingRequests())
	}
	assertForwarded(t, s, testHost)
}

func TestRequestTimesOutWhenTheClientNeverOpensTheTunnel(t *testing.T) {
	s := startStack(t)
	previous := tunnelConnectTimeout
	tunnelConnectTimeout = 200 * time.Millisecond
	t.Cleanup(func() { tunnelConnectTimeout = previous })

	// This client registers but ignores every request.
	defer newFakeClient(t, s, newBackend(t), true).close()

	_, err := request(s.httpPort, testHost)
	if err != nil {
		t.Fatalf("expected the connection to be closed cleanly, got %v", err)
	}
	if waiting := s.tunnels.WaitingRequests(); waiting != 0 {
		t.Fatalf("%d requests are still waiting after the timeout", waiting)
	}
}

func TestTunnelConnectionNobodyIsWaitingForIsClosed(t *testing.T) {
	s := startStack(t)

	conn, err := net.Dial("tcp", localAddr(s.tunnelPort))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	message := proto.NewMessage(testHost, "no-such-request", "init-request", []byte("no-such-request"))
	if err := proto.NewMessageStream(conn).SendMessage(message); err != nil {
		t.Fatal(err)
	}

	// The server must close the connection instead of keeping it for ever.
	conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	if _, err := conn.Read(make([]byte, 1)); err == nil {
		t.Fatal("the tunnel connection was left open")
	}
}

func TestReplacedClientConnectionIsClosed(t *testing.T) {
	s := startStack(t)
	newBackend(t)

	first := newFakeClient(t, s, "", false)
	defer first.close()
	second := newFakeClient(t, s, "", false)
	defer second.close()

	// The first connection belongs to a client that has been replaced, so the
	// server closes it.
	first.control.SetReadDeadline(time.Now().Add(2 * time.Second))
	if _, err := first.control.Read(make([]byte, 1)); err == nil {
		t.Fatal("the replaced control connection was left open")
	}
}
