package opencode

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestEventsFilterSharedStream(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, password, ok := r.BasicAuth()
		if !ok || user != "opencode" || password != "fixture" {
			http.Error(w, "unauthorized", 401)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		for _, id := range []string{"other", "ours"} {
			fmt.Fprintf(w, "event: session.execution.started\ndata: {\"type\":\"session.execution.started\",\"data\":{\"sessionID\":%q}}\n\n", id)
		}
	}))
	defer server.Close()
	stream, err := (Client{Origin: server.URL, Password: "fixture"}).SubscribeEvents(t.Context(), "ours")
	if err != nil {
		t.Fatal(err)
	}
	var count int
	for event := range stream {
		if event.Err != nil || event.Type != "session.execution.started" {
			t.Fatalf("unexpected event %+v", event)
		}
		count++
	}
	if count != 1 {
		t.Fatalf("received %d session events", count)
	}
}
