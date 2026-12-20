package proto

import (
	"bufio"
	"encoding/json"
	"errors"
	"io"
	"net"
	"sync"
)

// ErrClosed is returned by IsClosed for errors that merely mean a connection
// was closed, either end of the stream was reached or the socket was shut.
var ErrClosed = errors.New("connection closed")

// MessageStream reads and writes framed Messages over a single net.Conn.
//
// One json.Decoder is kept for the lifetime of the connection. Creating a new
// decoder per message would throw away whatever the previous decoder had read
// past the end of its message, silently dropping the next frame whenever two
// messages arrive in the same TCP segment.
//
// Writes are serialised with a mutex because every goroutine that sends on
// the connection shares it, and concurrent writes would interleave frames.
type MessageStream struct {
	conn net.Conn
	dec  *json.Decoder
	mu   sync.Mutex
}

func NewMessageStream(conn net.Conn) *MessageStream {
	return &MessageStream{conn: conn, dec: json.NewDecoder(conn)}
}

// Conn returns the underlying connection.
func (s *MessageStream) Conn() net.Conn {
	return s.conn
}

func (s *MessageStream) SendMessage(mess *Message) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return json.NewEncoder(s.conn).Encode(mess)
}

// ReceiveMessage reads the next message. The returned message is nil when an
// error is returned, so callers never see a half decoded message.
func (s *MessageStream) ReceiveMessage() (*Message, error) {
	message := &Message{}
	if err := s.dec.Decode(message); err != nil {
		return nil, err
	}
	return message, nil
}

// ReceiveMessageThenRaw reads exactly one Message from conn and returns a
// connection to use for everything read afterwards.
//
// This is for connections that carry one framed message followed by raw
// bytes. The decoder is allowed to read ahead, so any bytes it buffered past
// the message live in the returned connection rather than being lost. Reading
// from conn directly after this call drops those bytes.
func ReceiveMessageThenRaw(conn net.Conn) (*Message, net.Conn, error) {
	buffered := bufio.NewReader(conn)
	message := &Message{}
	if err := json.NewDecoder(buffered).Decode(message); err != nil {
		return nil, nil, err
	}
	return message, &bufferedConn{Conn: conn, reader: buffered}, nil
}

type bufferedConn struct {
	net.Conn
	reader *bufio.Reader
}

func (c *bufferedConn) Read(b []byte) (int, error) {
	return c.reader.Read(b)
}

// IsClosed reports whether err only means that a connection was closed.
func IsClosed(err error) bool {
	if err == nil {
		return false
	}
	return errors.Is(err, io.EOF) || errors.Is(err, net.ErrClosed) || errors.Is(err, ErrClosed)
}
