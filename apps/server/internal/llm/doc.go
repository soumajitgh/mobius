// Package llm manages a Mobius account's model profiles and provider connections.
//
// The application constructs a Service with a store and a provider validator,
// then passes it to modules that manage connections and profiles. Those modules
// take the owner ID from a trusted source, such as the authenticated principal.
//
// A runtime that only needs to use saved profiles can depend on ProfileResolver.
// ResolveProfile loads the selected model settings and the current credential in
// one operation. Callers should use the credential for that run and keep it out
// of logs and public responses.
//
// ConnectChatGPT registers a local ChatGPT session through a browser. The service
// renews its tokens when a profile needs them and passes only the access token to
// the runtime. SignOutChatGPT retains the registration so the account can reconnect.
package llm
