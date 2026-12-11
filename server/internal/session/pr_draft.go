package session

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/cloudwego/eino/adk"
	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"
	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/server/internal/llm"
	llmeino "github.com/soumajitgh/mobius/server/internal/llm/eino"
)

//go:embed prompts/pr_draft.md
var prDraftPrompt string

const (
	prDraftTimeout  = 25 * time.Second
	maxPRDraftInput = 12000
	maxPRTitleRunes = 120
)

// PRDraftInput summarizes a session's Git state for auto-generating PR fields.
type PRDraftInput struct {
	SessionTitle string
	Branch       string
	Base         string
	CommitLog    string
	DiffSummary  string
}

// GitCommit is one commit shown in the session's Git history timeline.
type GitCommit struct {
	Hash         string
	Subject      string
	RelativeTime string
	// Base marks the upstream merge-base commit where the session branched.
	Base bool
}

// PRDraft holds the pre-filled fields for the Create / Update PR dialog.
type PRDraft struct {
	Title          string
	Body           string
	CommitMessage  string
	Base           string
	Branch         string
	Files          int
	Additions      int
	Deletions      int
	HasUncommitted bool
	Generated      bool
	Commits        []GitCommit
}

// PRDraftGenerator auto-generates a PR title, body, and commit message from a
// session's changes.
type PRDraftGenerator interface {
	GeneratePRDraft(ctx context.Context, owner uuid.UUID, input PRDraftInput) (PRDraft, error)
}

// EinoPRDraftGenerator runs a single-turn Eino agent on the owner's default
// LLM profile to draft PR metadata from a session's diff.
type EinoPRDraftGenerator struct {
	profiles llm.ProfileResolver
	defaults llm.DefaultProfileResolver

	// newChatModel and newAgenticModel override model construction in tests.
	newChatModel    func(ctx context.Context, owner uuid.UUID, profileID string) (model.ToolCallingChatModel, error)
	newAgenticModel func(ctx context.Context, owner uuid.UUID, profileID string) (model.AgenticModel, error)
}

// NewEinoPRDraftGenerator creates an Eino-backed PR draft generator.
func NewEinoPRDraftGenerator(profiles llm.ProfileResolver, defaults llm.DefaultProfileResolver) *EinoPRDraftGenerator {
	return &EinoPRDraftGenerator{profiles: profiles, defaults: defaults}
}

func (g *EinoPRDraftGenerator) GeneratePRDraft(ctx context.Context, owner uuid.UUID, input PRDraftInput) (PRDraft, error) {
	if g == nil || g.defaults == nil || owner == uuid.Nil {
		return PRDraft{}, errors.New("PR draft generator is not configured")
	}
	profileID, err := g.defaults.DefaultProfile(ctx, owner)
	if err != nil {
		return PRDraft{}, err
	}
	if profileID == "" {
		return PRDraft{}, errors.New("no default LLM profile configured")
	}
	prompt := formatPRDraftInput(input)
	if prompt == "" {
		return PRDraft{}, ErrInvalid
	}

	raw, err := g.runAgent(ctx, owner, profileID, prompt)
	if err != nil {
		return PRDraft{}, err
	}
	draft, err := parsePRDraft(raw)
	if err != nil {
		return PRDraft{}, err
	}
	draft.Generated = true
	return draft, nil
}

func (g *EinoPRDraftGenerator) runAgent(ctx context.Context, owner uuid.UUID, profileID, input string) (string, error) {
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
		return runAgenticPRDraftAgent(ctx, agenticModel, input)
	}
	if err != nil {
		return "", err
	}
	return runChatPRDraftAgent(ctx, chatModel, input)
}

func runChatPRDraftAgent(ctx context.Context, chatModel model.ToolCallingChatModel, input string) (string, error) {
	a, err := adk.NewChatModelAgent(ctx, &adk.ChatModelAgentConfig{
		Name:          "pr_drafter",
		Description:   "Generates a pull request title, body, and commit message from a diff.",
		Instruction:   strings.TrimSpace(prDraftPrompt),
		Model:         chatModel,
		MaxIterations: 1,
	})
	if err != nil {
		return "", fmt.Errorf("create PR draft agent: %w", err)
	}
	events := a.Run(ctx, &adk.AgentInput{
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

func runAgenticPRDraftAgent(ctx context.Context, agenticModel model.AgenticModel, input string) (string, error) {
	a, err := adk.NewTypedChatModelAgent(ctx, &adk.TypedChatModelAgentConfig[*schema.AgenticMessage]{
		Name:          "pr_drafter",
		Description:   "Generates a pull request title, body, and commit message from a diff.",
		Instruction:   strings.TrimSpace(prDraftPrompt),
		Model:         agenticModel,
		MaxIterations: 1,
	})
	if err != nil {
		return "", fmt.Errorf("create PR draft agent: %w", err)
	}
	events := a.Run(ctx, &adk.TypedAgentInput[*schema.AgenticMessage]{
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

func formatPRDraftInput(in PRDraftInput) string {
	var b strings.Builder
	if in.SessionTitle != "" {
		fmt.Fprintf(&b, "Session title: %s\n", in.SessionTitle)
	}
	if in.Branch != "" {
		fmt.Fprintf(&b, "Branch: %s -> %s\n", in.Branch, in.Base)
	}
	if log := strings.TrimSpace(in.CommitLog); log != "" {
		fmt.Fprintf(&b, "\nCommits:\n%s\n", log)
	}
	if diff := strings.TrimSpace(in.DiffSummary); diff != "" {
		fmt.Fprintf(&b, "\nChanges:\n%s\n", diff)
	}
	return clipUTF8(strings.TrimSpace(b.String()), maxPRDraftInput)
}

func parsePRDraft(raw string) (PRDraft, error) {
	cleaned := strings.TrimSpace(raw)
	if strings.HasPrefix(cleaned, "```") {
		if idx := strings.Index(cleaned, "\n"); idx >= 0 {
			cleaned = cleaned[idx+1:]
		}
		if idx := strings.LastIndex(cleaned, "```"); idx >= 0 {
			cleaned = cleaned[:idx]
		}
		cleaned = strings.TrimSpace(cleaned)
	}
	if start, end := strings.Index(cleaned, "{"), strings.LastIndex(cleaned, "}"); start >= 0 && end > start {
		cleaned = cleaned[start : end+1]
	}
	var payload struct {
		Title         string `json:"title"`
		Body          string `json:"body"`
		CommitMessage string `json:"commit_message"`
	}
	if err := json.Unmarshal([]byte(cleaned), &payload); err != nil {
		return PRDraft{}, fmt.Errorf("parse PR draft JSON: %w", err)
	}
	title := clipRunes(strings.TrimSpace(strings.ReplaceAll(payload.Title, "\n", " ")), maxPRTitleRunes)
	body := strings.TrimSpace(payload.Body)
	commit := clipRunes(strings.TrimSpace(strings.ReplaceAll(payload.CommitMessage, "\n", " ")), maxPRTitleRunes)
	if title == "" {
		return PRDraft{}, errors.New("PR draft generator returned an empty title")
	}
	if commit == "" {
		commit = title
	}
	return PRDraft{Title: title, Body: body, CommitMessage: commit}, nil
}

func clipUTF8(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	cut := maxBytes
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}

func clipRunes(s string, maxRunes int) string {
	if utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	return string([]rune(s)[:maxRunes])
}
