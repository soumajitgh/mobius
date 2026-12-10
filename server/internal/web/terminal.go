package web

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/coder/websocket"
	"github.com/go-chi/chi/v5"
	"github.com/soumajitgh/mobius/server/internal/runner/protocol"
	"github.com/soumajitgh/mobius/server/internal/session"
	"github.com/soumajitgh/mobius/server/internal/web/templates/pages"
)

// sessionTerminals runs shells in session sandboxes; session.Manager
// provides it.
type sessionTerminals interface {
	OpenTerminal(ctx context.Context, sessionID string) (session.TerminalInfo, error)
	Terminals(sessionID string) []session.TerminalInfo
	AttachTerminal(sessionID, id string) (*session.TerminalView, error)
	CloseTerminal(sessionID, id string) error
}

const (
	terminalPing         = 25 * time.Second
	terminalWriteTimeout = 10 * time.Second
	// terminalPolicy lets the terminal page's xterm.js style what it draws:
	// it adds <style> elements and style attributes, which the dashboard's
	// policy otherwise refuses. Scripts stay limited to the dashboard's own.
	terminalPolicy = "default-src 'none'; script-src 'self'; style-src 'self' 'unsafe-inline'; font-src 'self'; connect-src 'self'; base-uri 'none'; frame-ancestors 'none'; form-action 'self'"
)

func (a projectAdmin) terminals() sessionTerminals {
	t, _ := a.Sessions.(sessionTerminals)
	return t
}

// terminalJSON is a shell as the terminal page sees it.
type terminalJSON struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Title    string `json:"title"`
	Running  bool   `json:"running"`
	ExitCode int    `json:"exitCode"`
}

func terminalList(infos []session.TerminalInfo) []terminalJSON {
	out := make([]terminalJSON, 0, len(infos))
	for _, t := range infos {
		out = append(out, terminalJSON{ID: t.ID, Name: t.Name, Title: t.Title, Running: t.Running, ExitCode: t.ExitCode})
	}
	return out
}

// sessionTerminalPage is the session's Terminal tab: its shells, one tab
// each. terminal.js opens and draws them.
func (a projectAdmin) sessionTerminalPage(w http.ResponseWriter, r *http.Request) {
	terms := a.terminals()
	if terms == nil {
		Error(w, r, http.StatusNotFound)
		return
	}
	s, ok := a.loadSession(w, r)
	if !ok {
		return
	}
	view := a.sessionView(r, s)
	view.View = pages.SessionViewTerminal
	shells, err := json.Marshal(terminalList(terms.Terminals(s.ID)))
	if err != nil {
		Error(w, r, http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Security-Policy", terminalPolicy)
	llmAdmin{logger: a.logger}.render(w, r, http.StatusOK, pages.SessionTerminal(view, string(shells), session.MaxTerminals))
}

// openTerminal starts a shell and answers with it as JSON.
func (a projectAdmin) openTerminal(w http.ResponseWriter, r *http.Request) {
	terms := a.terminals()
	if terms == nil {
		Error(w, r, http.StatusNotFound)
		return
	}
	s, ok := a.loadSession(w, r)
	if !ok {
		return
	}
	info, err := terms.OpenTerminal(r.Context(), s.ID)
	switch {
	case errors.Is(err, session.ErrTerminalLimit):
		writeTerminalJSON(w, http.StatusConflict, map[string]string{"error": "A session can have at most 5 shells. Close one to open another."})
		return
	case errors.Is(err, session.ErrNotReady):
		writeTerminalJSON(w, http.StatusConflict, map[string]string{"error": "The session has not started."})
		return
	case err != nil:
		a.logger.Errorw("open session terminal", "session", s.ID, "error", err)
		writeTerminalJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "The shell could not be started."})
		return
	}
	a.logger.Infow("session terminal opened", "session", s.ID, "terminal", info.ID)
	writeTerminalJSON(w, http.StatusCreated, terminalList([]session.TerminalInfo{info})[0])
}

func (a projectAdmin) closeTerminal(w http.ResponseWriter, r *http.Request) {
	terms := a.terminals()
	if terms == nil {
		Error(w, r, http.StatusNotFound)
		return
	}
	s, ok := a.loadSession(w, r)
	if !ok {
		return
	}
	id := chi.URLParam(r, "terminal")
	if err := terms.CloseTerminal(s.ID, id); err != nil {
		Error(w, r, http.StatusNotFound)
		return
	}
	a.logger.Infow("session terminal closed", "session", s.ID, "terminal", id)
	w.WriteHeader(http.StatusNoContent)
}

func writeTerminalJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

// terminalControl is a text message on a terminal's socket. The browser
// sends resize; the server sends title when the program in the shell's
// foreground changes, and end when the stream stops, saying why.
type terminalControl struct {
	Type   string `json:"type"`
	Title  string `json:"title,omitempty"`
	Cols   uint16 `json:"cols,omitempty"`
	Rows   uint16 `json:"rows,omitempty"`
	Reason string `json:"reason,omitempty"`
	Code   *int   `json:"code,omitempty"`
}

// terminalSocket connects a browser to one shell. Binary messages carry the
// terminal's bytes both ways: the shell's recent output first, then what it
// prints, and from the browser what is typed. Nothing a shell shows or reads
// is logged.
func (a projectAdmin) terminalSocket(w http.ResponseWriter, r *http.Request) {
	terms := a.terminals()
	if terms == nil {
		Error(w, r, http.StatusNotFound)
		return
	}
	s, ok := a.loadSession(w, r)
	if !ok {
		return
	}
	view, err := terms.AttachTerminal(s.ID, chi.URLParam(r, "terminal"))
	if err != nil {
		Error(w, r, http.StatusNotFound)
		return
	}
	defer view.Close()
	// Accept refuses other origins, so another site cannot reach the shell.
	conn, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	defer conn.CloseNow()
	conn.SetReadLimit(protocol.MaxTerminalFrame)

	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	if a.stopping != nil {
		defer context.AfterFunc(a.stopping, cancel)()
	}
	go func() {
		defer cancel()
		for {
			kind, data, err := conn.Read(ctx)
			if err != nil {
				return
			}
			if kind == websocket.MessageBinary {
				if view.Input(data) != nil {
					return
				}
				continue
			}
			var msg terminalControl
			if json.Unmarshal(data, &msg) == nil && msg.Type == "resize" && msg.Cols > 0 && msg.Rows > 0 {
				_ = view.Resize(min(msg.Cols, 1000), min(msg.Rows, 1000))
			}
		}
	}()

	write := func(kind websocket.MessageType, data []byte) bool {
		writing, done := context.WithTimeout(ctx, terminalWriteTimeout)
		defer done()
		return conn.Write(writing, kind, data) == nil
	}
	for replay := view.Replay; len(replay) > 0; {
		n := min(len(replay), protocol.MaxTerminalFrame)
		if !write(websocket.MessageBinary, replay[:n]) {
			return
		}
		replay = replay[n:]
	}
	sendTitle := func(title string) bool {
		data, err := json.Marshal(terminalControl{Type: "title", Title: title})
		return err == nil && write(websocket.MessageText, data)
	}
	if view.Title != "" && !sendTitle(view.Title) {
		return
	}
	ping := time.NewTicker(terminalPing)
	defer ping.Stop()
	for {
		select {
		case <-ctx.Done():
			if a.stopping != nil && a.stopping.Err() != nil {
				_ = conn.Close(websocket.StatusGoingAway, "the server is restarting")
			}
			return
		case <-ping.C:
			pinging, done := context.WithTimeout(ctx, terminalWriteTimeout)
			err := conn.Ping(pinging)
			done()
			if err != nil {
				return
			}
		case e, open := <-view.Events:
			if !open {
				reason, code := view.Ended()
				end := terminalControl{Type: "end", Reason: reason}
				if reason == "exited" {
					end.Code = &code
				}
				if data, err := json.Marshal(end); err == nil {
					_ = write(websocket.MessageText, data)
				}
				_ = conn.Close(websocket.StatusNormalClosure, reason)
				return
			}
			if e.Title != "" {
				if !sendTitle(e.Title) {
					return
				}
				continue
			}
			if !write(websocket.MessageBinary, e.Output) {
				return
			}
		}
	}
}
