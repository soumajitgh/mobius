package restapi

type LLMProfile struct {
	ConnectionId   string           `json:"connection_id"`
	ConnectionName *string          `json:"connection_name,omitempty" doc:"Display name of the provider connection, when set."`
	Harnesses      []SessionHarness `json:"harnesses" doc:"Harnesses that can run this profile."`
	Id             string           `json:"id"`
	IsDefault      bool             `json:"is_default"`
	Model          string           `json:"model"`
	Name           string           `json:"name"`
	Provider       string           `json:"provider"`
	Starred        bool             `json:"starred"`
	Thinking       *string          `json:"thinking,omitempty"`
}

type LLMProfileList struct {
	Profiles []LLMProfile `json:"profiles"`
}

type UpdateLLMProfileInput struct {
	Starred *bool `json:"starred" required:"true" nullable:"false" example:"true"`
}
