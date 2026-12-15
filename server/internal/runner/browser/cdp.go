package browser

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

// cdpReadLimit bounds one DevTools message: a screencast frame is a base64
// JPEG of at most the window's size.
const cdpReadLimit = 32 << 20

// cdpEvent is a DevTools event. Session names the attached target it comes
// from, or is empty for the browser.
type cdpEvent struct {
	Method  string
	Params  json.RawMessage
	Session string
}

type cdpMessage struct {
	ID        int64           `json:"id,omitempty"`
	Method    string          `json:"method,omitempty"`
	Params    json.RawMessage `json:"params,omitempty"`
	SessionID string          `json:"sessionId,omitempty"`
	Result    json.RawMessage `json:"result,omitempty"`
	Error     *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"error,omitempty"`
}

// cdpConn is a connection to a browser's DevTools endpoint, with targets
// attached in flat mode, so one connection carries every session.
type cdpConn struct {
	ws     *websocket.Conn
	ctx    context.Context
	cancel context.CancelFunc
	nextID atomic.Int64

	mu      sync.Mutex
	pending map[int64]chan cdpMessage
	err     error

	events chan cdpEvent
}

func dialCDP(ctx context.Context, socketURL string) (*cdpConn, error) {
	ws, _, err := websocket.Dial(ctx, socketURL, nil)
	if err != nil {
		return nil, err
	}
	ws.SetReadLimit(cdpReadLimit)
	connCtx, cancel := context.WithCancel(context.Background())
	c := &cdpConn{ws: ws, ctx: connCtx, cancel: cancel, pending: map[int64]chan cdpMessage{}, events: make(chan cdpEvent)}
	queued := make(chan cdpEvent)
	go c.queue(queued)
	go c.read(queued)
	return c, nil
}

// queue holds events until the view takes them, without bound, so the reader
// never waits and command replies keep arriving while the view is busy.
// Chromium sends the next screencast frame only once the last is
// acknowledged, which keeps the queue short.
func (c *cdpConn) queue(in <-chan cdpEvent) {
	defer close(c.events)
	var q []cdpEvent
	for {
		var out chan cdpEvent
		var head cdpEvent
		if len(q) > 0 {
			out, head = c.events, q[0]
		}
		select {
		case e, ok := <-in:
			if !ok {
				return
			}
			q = append(q, e)
		case out <- head:
			q = q[1:]
		case <-c.ctx.Done():
			return
		}
	}
}

func (c *cdpConn) read(queued chan<- cdpEvent) {
	defer close(queued)
	for {
		var msg cdpMessage
		if err := wsjson.Read(c.ctx, c.ws, &msg); err != nil {
			c.fail(err)
			return
		}
		if msg.ID != 0 {
			c.mu.Lock()
			reply := c.pending[msg.ID]
			delete(c.pending, msg.ID)
			c.mu.Unlock()
			if reply != nil {
				reply <- msg
			}
			continue
		}
		select {
		case queued <- cdpEvent{Method: msg.Method, Params: msg.Params, Session: msg.SessionID}:
		case <-c.ctx.Done():
			return
		}
	}
}

func (c *cdpConn) fail(err error) {
	c.mu.Lock()
	if c.err == nil {
		c.err = err
	}
	for id, reply := range c.pending {
		close(reply)
		delete(c.pending, id)
	}
	c.mu.Unlock()
	c.cancel()
}

// call sends a command and decodes its result into result, if not nil.
func (c *cdpConn) call(ctx context.Context, session, method string, params, result any) error {
	reply, err := c.send(ctx, session, method, params)
	if err != nil {
		return err
	}
	select {
	case msg, ok := <-reply:
		if !ok {
			return c.closedErr()
		}
		if msg.Error != nil {
			return fmt.Errorf("%s: %s", method, msg.Error.Message)
		}
		if result != nil && len(msg.Result) > 0 {
			return json.Unmarshal(msg.Result, result)
		}
		return nil
	case <-ctx.Done():
		c.forget(reply)
		return ctx.Err()
	}
}

// notify sends a command without waiting for its result.
func (c *cdpConn) notify(ctx context.Context, session, method string, params any) error {
	reply, err := c.send(ctx, session, method, params)
	if err == nil {
		c.forget(reply)
	}
	return err
}

func (c *cdpConn) send(ctx context.Context, session, method string, params any) (chan cdpMessage, error) {
	raw, err := json.Marshal(params)
	if err != nil {
		return nil, err
	}
	id := c.nextID.Add(1)
	reply := make(chan cdpMessage, 1)
	c.mu.Lock()
	if c.err != nil {
		c.mu.Unlock()
		return nil, c.closedErr()
	}
	c.pending[id] = reply
	c.mu.Unlock()
	if err := wsjson.Write(ctx, c.ws, cdpMessage{ID: id, Method: method, Params: raw, SessionID: session}); err != nil {
		c.fail(err)
		return nil, err
	}
	return reply, nil
}

// forget drops a pending reply nobody waits for.
func (c *cdpConn) forget(reply chan cdpMessage) {
	c.mu.Lock()
	for id, r := range c.pending {
		if r == reply {
			delete(c.pending, id)
		}
	}
	c.mu.Unlock()
}

func (c *cdpConn) closedErr() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.err != nil {
		return fmt.Errorf("browser connection closed: %w", c.err)
	}
	return errors.New("browser connection closed")
}

// done is closed when the connection ends.
func (c *cdpConn) done() <-chan struct{} { return c.ctx.Done() }

func (c *cdpConn) close() {
	c.fail(errors.New("closed"))
	_ = c.ws.Close(websocket.StatusNormalClosure, "")
}
