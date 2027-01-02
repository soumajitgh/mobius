package httpkit

import (
	"net/http"

	"github.com/coder/websocket"
)

// AcceptSocket runs after the route has checked the origin. The WebSocket
// library writes plain text on handshake failure. Preserve its status and
// protocol headers while replacing that body with the API's problem format.
func AcceptSocket(w http.ResponseWriter, r *http.Request) (*websocket.Conn, error) {
	return websocket.Accept(&handshakeWriter{ResponseWriter: w}, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
}

type handshakeWriter struct {
	http.ResponseWriter
	committed bool
}

func (w *handshakeWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w *handshakeWriter) WriteHeader(status int) {
	if w.committed {
		return
	}
	w.committed = true
	switch {
	case status == http.StatusSwitchingProtocols:
		w.ResponseWriter.WriteHeader(status)
	case status >= 500:
		WriteProblem(w.ResponseWriter, status, "stream_unavailable")
	default:
		WriteProblem(w.ResponseWriter, status, "invalid_input")
	}
}

// The successful handshake has no body. Discard the library's error text.
func (w *handshakeWriter) Write(b []byte) (int, error) { return len(b), nil }
