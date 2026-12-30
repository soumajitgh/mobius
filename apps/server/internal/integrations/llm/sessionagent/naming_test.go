package sessionagent

import (
	"context"
	"testing"

	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"
	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/apps/server/internal/integrations/llm"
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

func TestEinoTitleGenerator(t *testing.T) {
	owner := uuid.New()
	chat := &stubChatModel{reply: "Title: \"Fix login redirect bug.\"\nExtra details"}
	gen := NewEinoTitleGeneratorForTest(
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
	noDefault := NewEinoTitleGeneratorForTest(stubDefaultProfile{id: ""}, nil)
	if _, err := noDefault.GenerateTitle(t.Context(), owner, "hello"); err == nil {
		t.Fatal("expected error when no default profile is configured")
	}
}

func NewEinoTitleGeneratorForTest(
	defaults llm.DefaultProfileResolver,
	newChat func(ctx context.Context, owner uuid.UUID, profileID string) (model.ToolCallingChatModel, error),
) *EinoTitleGenerator {
	return &EinoTitleGenerator{defaults: defaults, newChatModel: newChat}
}
