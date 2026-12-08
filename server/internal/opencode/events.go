package opencode

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
)

// Event contains progress metadata only. Credentials, tool output, and model
// reasoning from the shared event stream are never forwarded to callers.
type Event struct {
	Type string
	Err  error
}

func (c Client) SubscribeEvents(ctx context.Context, sessionID string) (<-chan Event, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", c.Origin+"/api/event", nil)
	if err != nil {
		return nil, err
	}
	req.SetBasicAuth("opencode", c.Password)
	req.Header.Set("Accept", "text/event-stream")
	res, err := transport.Do(req)
	if err != nil {
		return nil, err
	}
	if res.StatusCode != http.StatusOK {
		res.Body.Close()
		return nil, fmt.Errorf("OpenCode events returned %d", res.StatusCode)
	}
	events := make(chan Event)
	go func() {
		defer close(events)
		defer res.Body.Close()
		send := func(e Event) bool {
			select {
			case events <- e:
				return true
			case <-ctx.Done():
				return false
			}
		}
		scanner := bufio.NewScanner(res.Body)
		scanner.Buffer(make([]byte, 4096), 1<<20)
		var data strings.Builder
		for scanner.Scan() {
			line := scanner.Text()
			if strings.HasPrefix(line, "data:") {
				data.WriteString(strings.TrimPrefix(strings.TrimPrefix(line, "data:"), " "))
				data.WriteByte('\n')
				if data.Len() > 1<<20 {
					send(Event{Err: fmt.Errorf("OpenCode event too large")})
					return
				}
				continue
			}
			if line != "" || data.Len() == 0 {
				continue
			}
			var wire struct {
				Type string
				Data struct{ SessionID string }
			}
			err := json.Unmarshal([]byte(data.String()), &wire)
			data.Reset()
			if err != nil {
				send(Event{Err: err})
				return
			}
			if wire.Data.SessionID == sessionID && !send(Event{Type: wire.Type}) {
				return
			}
		}
		if err := scanner.Err(); err != nil && ctx.Err() == nil {
			send(Event{Err: err})
		}
	}()
	return events, nil
}
