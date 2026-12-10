package session

import (
	"context"

	"github.com/cloudwego/eino/components/model"
	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/server/internal/llm"
)

func NewEinoTitleGeneratorForTest(
	defaults llm.DefaultProfileResolver,
	newChat func(ctx context.Context, owner uuid.UUID, profileID string) (model.ToolCallingChatModel, error),
) *EinoTitleGenerator {
	return &EinoTitleGenerator{defaults: defaults, newChatModel: newChat}
}
