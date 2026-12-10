package session_test

import (
	"context"
	"encoding/json"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"
	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/server/internal/runner/protocol"
	"github.com/soumajitgh/mobius/server/internal/session"
)

type stubDefaultProfile struct {
	id  string
	err error
}

func (s stubDefaultProfile) DefaultProfile(context.Context, uuid.UUID) (string, error) {
	return s.id, s.err
}

type stubChatModel struct {
	reply string
	err   error
	got   []*schema.Message
}

func (m *stubChatModel) Generate(_ context.Context, input []*schema.Message, _ ...model.Option) (*schema.Message, error) {
	m.got = input
	if m.err != nil {
		return nil, m.err
	}
	return schema.AssistantMessage(m.reply, nil), nil
}

func (m *stubChatModel) Stream(ctx context.Context, input []*schema.Message, opts ...model.Option) (*schema.StreamReader[*schema.Message], error) {
	msg, err := m.Generate(ctx, input, opts...)
	if err != nil {
		return nil, err
	}
	return schema.StreamReaderFromArray([]*schema.Message{msg}), nil
}

func (m *stubChatModel) WithTools([]*schema.ToolInfo) (model.ToolCallingChatModel, error) {
	return m, nil
}

type stubTitleGenerator struct {
	fn    func(ctx context.Context, owner uuid.UUID, message string) (string, error)
	calls atomic.Int32
}

func (g *stubTitleGenerator) GenerateTitle(ctx context.Context, owner uuid.UUID, message string) (string, error) {
	g.calls.Add(1)
	return g.fn(ctx, owner, message)
}

func quickTurn(_ protocol.Command, _ <-chan protocol.Command, out *json.Encoder) bool {
	_ = out.Encode(protocol.Event{Type: protocol.EventChunk, Item: "m1", Kind: protocol.ChunkMessage, Text: "ok"})
	_ = out.Encode(protocol.Event{Type: protocol.EventTurnEnded, StopReason: "end_turn"})
	return false
}

func TestEinoTitleGenerator(t *testing.T) {
	owner := uuid.New()
	chat := &stubChatModel{reply: "Title: \"Fix login redirect bug.\"\nExtra details"}
	gen := session.NewEinoTitleGeneratorForTest(
		stubDefaultProfile{id: "default-prof"},
		func(_ context.Context, gotOwner uuid.UUID, gotProfile string) (model.ToolCallingChatModel, error) {
			if gotOwner != owner || gotProfile != "default-prof" {
				t.Fatalf("unexpected model lookup: owner=%v profile=%q", gotOwner, gotProfile)
			}
			return chat, nil
		},
	)

	title, err := gen.GenerateTitle(t.Context(), owner, "Fix the redirect loop after login")
	if err != nil {
		t.Fatalf("GenerateTitle() error = %v", err)
	}
	if title != "Fix login redirect bug" {
		t.Fatalf("GenerateTitle() = %q, want %q", title, "Fix login redirect bug")
	}
	if len(chat.got) < 2 {
		t.Fatalf("expected system + user messages, got %d", len(chat.got))
	}

	// Missing default profile returns an error.
	noDefault := session.NewEinoTitleGeneratorForTest(stubDefaultProfile{id: ""}, nil)
	if _, err := noDefault.GenerateTitle(t.Context(), owner, "hello"); err == nil {
		t.Fatal("expected error when no default profile is configured")
	}
}

func TestAutoRenameOnFirstMessage(t *testing.T) {
	t.Run("renames on first message and publishes title event", func(t *testing.T) {
		namer := &stubTitleGenerator{
			fn: func(_ context.Context, _ uuid.UUID, msg string) (string, error) {
				if msg != "Add dark mode toggle" {
					t.Errorf("unexpected naming input: %q", msg)
				}
				return "Add dark mode toggle", nil
			},
		}
		m, _, projectID := setupWith(t, &hostRuntime{turn: quickTurn}, func(o *session.Options) {
			o.TitleGenerator = namer
		})
		s := create(t, m, projectID)
		settled(t, m, s.ID)

		sub, err := m.Subscribe(t.Context(), s.ID, 0)
		if err != nil {
			t.Fatal(err)
		}
		if err := m.Send(t.Context(), s.ID, "Add dark mode toggle"); err != nil {
			t.Fatal(err)
		}

		deadline := time.After(5 * time.Second)
		gotTitleEvent := false
		for !gotTitleEvent {
			select {
			case ev := <-sub:
				if ev.Type == session.EventTitleChanged && ev.Text == "Add dark mode toggle" {
					gotTitleEvent = true
				}
			case <-deadline:
				t.Fatal("did not receive EventTitleChanged")
			}
		}
		got, err := m.Get(t.Context(), s.ID)
		if err != nil || got.Title != "Add dark mode toggle" {
			t.Fatalf("Get() title = %q, err = %v", got.Title, err)
		}

		waitIdle(t, m, s.ID)
		if err := m.Send(t.Context(), s.ID, "Also add keyboard shortcut"); err != nil {
			t.Fatal(err)
		}
		waitIdle(t, m, s.ID)
		if namer.calls.Load() != 1 {
			t.Fatalf("namer calls = %d, want 1", namer.calls.Load())
		}
	})

	t.Run("keeps New session when naming workflow fails", func(t *testing.T) {
		done := make(chan struct{})
		namer := &stubTitleGenerator{
			fn: func(context.Context, uuid.UUID, string) (string, error) {
				defer close(done)
				return "", errors.New("provider timeout")
			},
		}
		m, _, projectID := setupWith(t, &hostRuntime{turn: quickTurn}, func(o *session.Options) {
			o.TitleGenerator = namer
		})
		s := create(t, m, projectID)
		settled(t, m, s.ID)

		if err := m.Send(t.Context(), s.ID, "Refactor auth middleware"); err != nil {
			t.Fatal(err)
		}
		<-done
		waitIdle(t, m, s.ID)

		got, err := m.Get(t.Context(), s.ID)
		if err != nil || got.Title != session.DefaultTitle {
			t.Fatalf("Get() title = %q, want %q (err=%v)", got.Title, session.DefaultTitle, err)
		}
	})

	t.Run("does not overwrite manual rename", func(t *testing.T) {
		release := make(chan struct{})
		started := make(chan struct{})
		namer := &stubTitleGenerator{
			fn: func(context.Context, uuid.UUID, string) (string, error) {
				close(started)
				<-release
				return "Generated title", nil
			},
		}
		m, _, projectID := setupWith(t, &hostRuntime{turn: quickTurn}, func(o *session.Options) {
			o.TitleGenerator = namer
		})
		s := create(t, m, projectID)
		settled(t, m, s.ID)

		if err := m.Send(t.Context(), s.ID, "Investigate memory leak"); err != nil {
			t.Fatal(err)
		}
		<-started
		if err := m.Rename(t.Context(), s.ID, "My custom title"); err != nil {
			t.Fatal(err)
		}
		close(release)
		waitIdle(t, m, s.ID)
		m.Close()

		got, err := m.Get(t.Context(), s.ID)
		if err != nil || got.Title != "My custom title" {
			t.Fatalf("Get() title = %q, want %q (err=%v)", got.Title, "My custom title", err)
		}
	})
}

func waitIdle(t *testing.T, m *session.Manager, id string) {
	t.Helper()
	for range 200 {
		if !m.Running(id) {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("session turn did not finish")
}
