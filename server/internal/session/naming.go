package session

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/cloudwego/eino/adk"
	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"
	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/server/internal/llm"
	llmeino "github.com/soumajitgh/mobius/server/internal/llm/eino"
)

//go:embed prompts/title.md
var titlePrompt string

const (
	// DefaultTitle is the initial name given to a newly created session until
	// the naming workflow or the user renames it.
	DefaultTitle = "New session"

	// namingTimeout bounds one session-naming LLM call.
	namingTimeout = 15 * time.Second

	// maxNamingInput bounds how much of the first message is sent to the naming agent.
	maxNamingInput = 2000
)

// TitleGenerator produces a short title for a session from its first user message.
type TitleGenerator interface {
	GenerateTitle(ctx context.Context, owner uuid.UUID, message string) (string, error)
}

// EinoTitleGenerator runs a single-turn Eino agent on the owner's default LLM
// profile to name a session from its first message.
type EinoTitleGenerator struct {
	profiles llm.ProfileResolver
	defaults llm.DefaultProfileResolver

	// newChatModel and newAgenticModel override model construction in tests.
	newChatModel    func(ctx context.Context, owner uuid.UUID, profileID string) (model.ToolCallingChatModel, error)
	newAgenticModel func(ctx context.Context, owner uuid.UUID, profileID string) (model.AgenticModel, error)
}

// NewEinoTitleGenerator creates an Eino-backed session naming agent.
func NewEinoTitleGenerator(profiles llm.ProfileResolver, defaults llm.DefaultProfileResolver) *EinoTitleGenerator {
	return &EinoTitleGenerator{profiles: profiles, defaults: defaults}
}

func (g *EinoTitleGenerator) GenerateTitle(ctx context.Context, owner uuid.UUID, message string) (string, error) {
	if g == nil || g.defaults == nil || owner == uuid.Nil {
		return "", errors.New("title generator is not configured")
	}
	profileID, err := g.defaults.DefaultProfile(ctx, owner)
	if err != nil {
		return "", err
	}
	if profileID == "" {
		return "", errors.New("no default LLM profile configured")
	}
	input := clipNamingInput(message)
	if input == "" {
		return "", ErrInvalid
	}

	raw, err := g.runAgent(ctx, owner, profileID, input)
	if err != nil {
		return "", err
	}
	title := sanitizeTitle(raw)
	if title == "" {
		return "", errors.New("naming agent returned an empty title")
	}
	return title, nil
}

func (g *EinoTitleGenerator) runAgent(ctx context.Context, owner uuid.UUID, profileID, input string) (string, error) {
	createChat := g.newChatModel
	createAgentic := g.newAgenticModel
	if createChat == nil {
		createChat = func(ctx context.Context, owner uuid.UUID, id string) (model.ToolCallingChatModel, error) {
			return llmeino.NewFactory(g.profiles, owner).Create(ctx, id)
		}
	}
	if createAgentic == nil {
		createAgentic = func(ctx context.Context, owner uuid.UUID, id string) (model.AgenticModel, error) {
			return llmeino.NewFactory(g.profiles, owner).CreateChatGPT(ctx, id)
		}
	}

	chatModel, err := createChat(ctx, owner, profileID)
	if errors.Is(err, llmeino.ErrResponsesModelRequired) {
		agenticModel, err := createAgentic(ctx, owner, profileID)
		if err != nil {
			return "", err
		}
		return runAgenticNamingAgent(ctx, agenticModel, input)
	}
	if err != nil {
		return "", err
	}
	return runChatNamingAgent(ctx, chatModel, input)
}

func runChatNamingAgent(ctx context.Context, chatModel model.ToolCallingChatModel, input string) (string, error) {
	agent, err := adk.NewChatModelAgent(ctx, &adk.ChatModelAgentConfig{
		Name:          "session_namer",
		Description:   "Generates a short session title from the first user message.",
		Instruction:   strings.TrimSpace(titlePrompt),
		Model:         chatModel,
		MaxIterations: 1,
	})
	if err != nil {
		return "", fmt.Errorf("create naming agent: %w", err)
	}
	events := agent.Run(ctx, &adk.AgentInput{
		Messages: []*schema.Message{schema.UserMessage(input)},
	})
	var out strings.Builder
	for event, ok := events.Next(); ok; event, ok = events.Next() {
		if event.Err != nil {
			return "", event.Err
		}
		if event.Output == nil || event.Output.MessageOutput == nil || event.Output.MessageOutput.Message == nil {
			continue
		}
		out.WriteString(event.Output.MessageOutput.Message.Content)
	}
	return out.String(), nil
}

func runAgenticNamingAgent(ctx context.Context, agenticModel model.AgenticModel, input string) (string, error) {
	agent, err := adk.NewTypedChatModelAgent(ctx, &adk.TypedChatModelAgentConfig[*schema.AgenticMessage]{
		Name:          "session_namer",
		Description:   "Generates a short session title from the first user message.",
		Instruction:   strings.TrimSpace(titlePrompt),
		Model:         agenticModel,
		MaxIterations: 1,
	})
	if err != nil {
		return "", fmt.Errorf("create naming agent: %w", err)
	}
	events := agent.Run(ctx, &adk.TypedAgentInput[*schema.AgenticMessage]{
		Messages: []*schema.AgenticMessage{schema.UserAgenticMessage(input)},
	})
	var out strings.Builder
	for event, ok := events.Next(); ok; event, ok = events.Next() {
		if event.Err != nil {
			return "", event.Err
		}
		if event.Output == nil || event.Output.MessageOutput == nil || event.Output.MessageOutput.Message == nil {
			continue
		}
		for _, block := range event.Output.MessageOutput.Message.ContentBlocks {
			if block.AssistantGenText != nil {
				out.WriteString(block.AssistantGenText.Text)
			}
		}
	}
	return out.String(), nil
}

func clipNamingInput(s string) string {
	s = strings.TrimSpace(s)
	if len(s) <= maxNamingInput {
		return s
	}
	cut := maxNamingInput
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}

// sanitizeTitle cleans a model-generated title into a short, valid session title.
func sanitizeTitle(raw string) string {
	raw = strings.TrimSpace(raw)
	if line, _, ok := strings.Cut(raw, "\n"); ok {
		raw = line
	}
	raw = strings.TrimSpace(raw)
	for _, prefix := range []string{"Title:", "title:", "Session:", "session:"} {
		if strings.HasPrefix(raw, prefix) {
			raw = strings.TrimSpace(strings.TrimPrefix(raw, prefix))
		}
	}
	raw = strings.Trim(raw, "\"'`*_# ")
	raw = strings.TrimRight(raw, ".,!?:;—–-")
	raw = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, raw)
	title := strings.Join(strings.Fields(raw), " ")
	if title == "" || !utf8.ValidString(title) {
		return ""
	}
	if utf8.RuneCountInString(title) > MaxTitleLength {
		runes := []rune(title)
		title = strings.TrimSpace(string(runes[:MaxTitleLength]))
	}
	return title
}
