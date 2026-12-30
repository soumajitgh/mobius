package eino

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cloudwego/eino/adk"
	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/components/tool/utils"
	"github.com/cloudwego/eino/compose"
	"github.com/cloudwego/eino/schema"
	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/apps/server/internal/integrations/llm"
)

type chatGPTAuthenticator struct {
	refreshed atomic.Int32
}

func (*chatGPTAuthenticator) SignIn(context.Context, string, *llm.OAuthTokens, llm.BrowserOpener, string) (llm.OAuthTokens, error) {
	return llm.OAuthTokens{}, errors.New("unexpected sign-in")
}

func (a *chatGPTAuthenticator) Refresh(_ context.Context, session llm.OAuthTokens) (llm.OAuthTokens, error) {
	a.refreshed.Add(1)
	session.AccessToken = "updated-oauth-token"
	session.RefreshToken = "updated-refresh-token"
	session.ExpiresAt = time.Now().Add(time.Hour)
	return session, nil
}

func (*chatGPTAuthenticator) Revoke(context.Context, llm.OAuthTokens) error { return nil }

func TestChatGPTModelWithEinoAgent(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	store := testStore(t)
	owner := uuid.New()
	if _, err := store.ChatGPTHostID(ctx); err != nil {
		t.Fatal(err)
	}
	_, err := store.UpdateChatGPT(ctx, owner, "connection", "", func(*llm.OAuthTokens) (*llm.OAuthTokens, error) {
		return &llm.OAuthTokens{
			AccessToken: "initial-oauth-token", RefreshToken: "initial-refresh-token",
			IDToken: "id-token", ClientID: "issued-client", Subject: "subject",
			Scope: "resource.invoke chatgpt.tokens.use.direct", ExpiresAt: time.Now().Add(time.Hour),
		}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SaveProfile(ctx, owner, llm.Profile{ID: "profile", Name: "Test", ConnectionID: "connection", Model: "test-model"}); err != nil {
		t.Fatal(err)
	}
	auth := &chatGPTAuthenticator{}
	service := llm.NewService(store, nil, auth)
	factory := NewFactory(service, owner)
	var calls atomic.Int32
	factory.client.Transport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
		var body struct {
			Store  *bool
			Stream bool
			Model  string
			Input  []struct {
				Type      string
				Role      string
				CallID    string `json:"call_id"`
				Namespace string
			}
			Tools []struct {
				Type  string
				Name  string
				Tools []struct{ Name string }
			}
		}
		if err := readRequestJSON(req, &body); err != nil {
			return nil, err
		}
		if req.URL.String() != openAIBaseURL+"/responses" || body.Model != "test-model" ||
			body.Store == nil || *body.Store || !body.Stream || len(body.Input) < 2 || body.Input[0].Role != "developer" {
			t.Errorf("wrong ChatGPT Responses request: %s %+v", req.URL, body)
		}
		if len(body.Tools) != 1 || body.Tools[0].Type != "namespace" || body.Tools[0].Name != "mobius" ||
			len(body.Tools[0].Tools) != 1 || body.Tools[0].Tools[0].Name != "lookup" {
			t.Errorf("missing namespaced tool: %+v", body.Tools)
		}
		switch calls.Add(1) {
		case 1:
			if req.Header.Get("Authorization") != "Bearer initial-oauth-token" {
				t.Error("initial OAuth token was not sent")
			}
			if _, err := store.UpdateChatGPT(req.Context(), owner, "connection", "", func(current *llm.OAuthTokens) (*llm.OAuthTokens, error) {
				current.ExpiresAt = time.Now().Add(-time.Minute)
				return current, nil
			}); err != nil {
				return nil, err
			}
			return testResponse(req, "text/event-stream", chatGPTEvents(
				`{"type":"response.output_item.added","output_index":0,"item":{"id":"fc_1","type":"function_call","call_id":"call_1","name":"lookup","namespace":"mobius","arguments":"","status":"in_progress"}}`,
				`{"type":"response.function_call_arguments.delta","output_index":0,"item_id":"fc_1","delta":"{}"}`,
				`{"type":"response.output_item.done","output_index":0,"item":{"id":"fc_1","type":"function_call","call_id":"call_1","name":"lookup","namespace":"mobius","arguments":"{}","status":"completed"}}`,
				`{"type":"response.completed","response":{"id":"resp_1","status":"completed"}}`,
			)), nil
		case 2:
			if req.Header.Get("Authorization") != "Bearer updated-oauth-token" {
				t.Error("refreshed OAuth token was not sent")
			}
			var foundCall, foundResult bool
			for _, item := range body.Input {
				foundCall = foundCall || item.Type == "function_call" && item.CallID == "call_1" && item.Namespace == "mobius"
				foundResult = foundResult || item.Type == "function_call_output" && item.CallID == "call_1"
			}
			if !foundCall || !foundResult {
				t.Errorf("request did not replay the namespaced call and tool result: %+v", body.Input)
			}
			return testResponse(req, "text/event-stream", chatGPTEvents(
				`{"type":"response.output_item.added","output_index":0,"item":{"id":"msg_1","type":"message","role":"assistant","status":"in_progress","content":[]}}`,
				`{"type":"response.content_part.added","output_index":0,"item_id":"msg_1","content_index":0,"part":{"type":"output_text","text":"","annotations":[]}}`,
				`{"type":"response.output_text.delta","output_index":0,"item_id":"msg_1","content_index":0,"delta":"hello"}`,
				`{"type":"response.output_item.done","output_index":0,"item":{"id":"msg_1","type":"message","role":"assistant","status":"completed","content":[{"type":"output_text","text":"hello","annotations":[]}]}}`,
				`{"type":"response.completed","response":{"id":"resp_2","status":"completed"}}`,
			)), nil
		default:
			return nil, errors.New("unexpected Responses request")
		}
	})
	model, err := factory.CreateChatGPT(ctx, "profile")
	if err != nil {
		t.Fatal(err)
	}
	var toolCalls atomic.Int32
	lookup, err := utils.InferTool("lookup", "Look up a test value", func(context.Context, struct{}) (string, error) {
		toolCalls.Add(1)
		return "test result", nil
	})
	if err != nil {
		t.Fatal(err)
	}
	agent, err := adk.NewTypedChatModelAgent(ctx, &adk.TypedChatModelAgentConfig[*schema.AgenticMessage]{
		Name: "Test", Instruction: "Use lookup to answer.", Model: model, MaxIterations: 3,
		ToolsConfig: adk.ToolsConfig{ToolsNodeConfig: compose.ToolsNodeConfig{Tools: []tool.BaseTool{lookup}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	events := agent.Run(ctx, &adk.TypedAgentInput[*schema.AgenticMessage]{
		Messages: []*schema.AgenticMessage{schema.UserAgenticMessage("use lookup")},
	})
	var text string
	for event, ok := events.Next(); ok; event, ok = events.Next() {
		if event.Err != nil {
			t.Fatal(event.Err)
		}
		if event.Output == nil || event.Output.MessageOutput == nil || event.Output.MessageOutput.Message == nil {
			continue
		}
		for _, block := range event.Output.MessageOutput.Message.ContentBlocks {
			if block.AssistantGenText != nil {
				text += block.AssistantGenText.Text
			}
		}
	}
	if calls.Load() != 2 || toolCalls.Load() != 1 || auth.refreshed.Load() != 1 || text != "hello" {
		t.Fatalf("requests=%d tool calls=%d refreshes=%d output=%q", calls.Load(), toolCalls.Load(), auth.refreshed.Load(), text)
	}
	factory.client.Transport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
		req.Body.Close()
		return testResponse(req, "text/event-stream", chatGPTEvents(
			`{"type":"response.created","response":{"id":"truncated","status":"in_progress"}}`,
		)), nil
	})
	if _, err := model.Generate(ctx, []*schema.AgenticMessage{schema.UserAgenticMessage("hi")}); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("truncated stream returned %v", err)
	}
	if err := service.SignOutChatGPT(ctx, owner, "connection"); err != nil {
		t.Fatal(err)
	}
	if _, err := model.Generate(ctx, []*schema.AgenticMessage{schema.UserAgenticMessage("hi")}); !errors.Is(err, llm.ErrChatGPTSignInRequired) {
		t.Fatalf("inference after sign-out returned %v", err)
	}
}

func chatGPTEvents(events ...string) string {
	var stream strings.Builder
	for _, event := range events {
		var header struct{ Type string }
		if err := json.Unmarshal([]byte(event), &header); err != nil {
			panic(err)
		}
		fmt.Fprintf(&stream, "event: %s\ndata: %s\n\n", header.Type, event)
	}
	return stream.String()
}
