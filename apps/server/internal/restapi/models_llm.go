package restapi

type LLMProfile struct {
	ConnectionId   string           `json:"connection_id"`
	ConnectionName *string          `json:"connection_name,omitempty" doc:"Display name of the provider connection, when set."`
	Harnesses      []SessionHarness `json:"harnesses" doc:"Harnesses that can run this profile."`
	Id             string           `json:"id"`
	IsDefault      bool             `json:"is_default"`
	Model          string           `json:"model"`
	Name           string           `json:"name"`
	Provider       string           `json:"provider_id"`
	Starred        bool             `json:"starred"`
	Thinking       *string          `json:"thinking,omitempty"`
}

type LLMProfileList struct {
	Profiles []LLMProfile `json:"items"`
}

type UpdateLLMProfileInput struct {
	Name     *string `json:"name,omitempty" maxLength:"128" example:"Work"`
	Thinking *string `json:"thinking,omitempty" doc:"Empty clears the thinking level."`
	Starred  *bool   `json:"starred,omitempty"`
}
type CreateProfileInput struct {
	ConnectionID string  `json:"connection_id"`
	Model        string  `json:"model"`
	Name         *string `json:"name,omitempty" maxLength:"128" example:"Work"`
	Thinking     *string `json:"thinking,omitempty"`
}
type Model struct {
	ID             string   `json:"id" doc:"Opaque model catalog identifier."`
	ProviderID     string   `json:"provider_id"`
	ConnectionID   string   `json:"connection_id"`
	Model          string   `json:"model" doc:"Provider model name to use when creating a profile."`
	ThinkingLevels []string `json:"thinking_levels"`
}
type ModelList struct {
	Items []Model `json:"items"`
}
