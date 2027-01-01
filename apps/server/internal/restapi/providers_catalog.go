package restapi

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/soumajitgh/mobius/apps/server/internal/gitprovider"
	"github.com/soumajitgh/mobius/apps/server/internal/restapi/middleware"
)

type providerFilter struct {
	Category  string `query:"category" enum:"git,llm" doc:"Restrict results to Git or LLM providers."`
	Connected string `query:"connected" enum:"true,false" doc:"Filter by presence of saved connections."`
}

type connectionFilter struct {
	Category string `query:"category" enum:"git,llm" doc:"Restrict results to Git or LLM providers."`
}

func (h *providerHandlers) catalog(ctx context.Context, category string) ([]Provider, error) {
	connections, err := h.connections(ctx, category)
	if err != nil {
		return nil, err
	}
	counts := map[string]int{}
	for _, c := range connections {
		counts[c.ProviderID]++
	}
	out := []Provider{}
	if category != "llm" {
		for _, g := range apiGitProviderCatalog {
			available := h.supportsGit(g.ID)
			out = append(out, Provider{
				ID: g.ID, Name: g.Name, Category: "git", Available: available,
				Connected: counts[g.ID] > 0, ConnectionCount: counts[g.ID], AuthMethods: []string{"token"},
				Capabilities: ProviderCapabilities{MultipleConnections: available, CustomHost: available && h.Git.SupportsCustomHost(gitprovider.Kind(g.ID))},
				DefaultHost:  g.DefaultHost, HostPlaceholder: g.HostPlaceholder,
				TokenLabel: g.TokenLabel, TokenPlaceholder: g.TokenPlaceholder, TokenURL: g.TokenURL,
			})
		}
	}
	if category != "git" {
		local := isDirectLoopback(httpRequest(ctx))
		for _, l := range apiLLMProviderCatalog {
			available := h.LLM != nil && (!l.LocalOnly || local) && (l.Method != "subscription" || h.AuthSessions != nil)
			out = append(out, Provider{
				ID: l.ID, Name: l.Name, Category: "llm", Available: available,
				Connected: counts[l.ID] > 0, ConnectionCount: counts[l.ID], AuthMethods: []string{l.Method},
				Capabilities: ProviderCapabilities{MultipleConnections: true, LocalOnly: l.LocalOnly},
				SignInLabel:  l.SignInLabel, KeyURL: l.KeyURL,
			})
		}
		// Connections provisioned outside the API (such as Ollama) are discoverable
		// without advertising a sign-in method that clients cannot use.
		for _, c := range connections {
			if c.Category != "llm" || providerCategory(c.ProviderID) != "" || counts[c.ProviderID] == 0 {
				continue
			}
			out = append(out, Provider{ID: c.ProviderID, Name: c.ProviderID, Category: "llm",
				Connected: true, ConnectionCount: counts[c.ProviderID], AuthMethods: []string{}})
			delete(counts, c.ProviderID)
		}
	}
	return out, nil
}

func (h *providerHandlers) listProviders(ctx context.Context, in *providerFilter) (*response[ProviderList], error) {
	items, err := h.catalog(ctx, in.Category)
	if err != nil {
		return nil, err
	}
	if in.Connected != "" {
		items = slices.DeleteFunc(items, func(p Provider) bool { return p.Connected != (in.Connected == "true") })
	}
	return respond(ProviderList{Providers: items}), nil
}

func providerCategory(id string) string {
	for _, entry := range apiGitProviderCatalog {
		if entry.ID == id {
			return "git"
		}
	}
	if _, ok := findLLMCatalogEntry(id); ok {
		return "llm"
	}
	return ""
}

func (h *providerHandlers) getProvider(ctx context.Context, in *ProviderPath) (*response[Provider], error) {
	category := providerCategory(in.Provider)
	if category == "" {
		category = "llm"
	}
	items, err := h.catalog(ctx, category)
	if err != nil {
		return nil, err
	}
	for _, p := range items {
		if p.ID == in.Provider {
			return respond(p), nil
		}
	}
	return nil, problem(http.StatusNotFound, "not_found")
}

func (h *providerHandlers) connections(ctx context.Context, category string) ([]ProviderConnection, error) {
	owner := middleware.PrincipalFrom(ctx).User.ID
	out := []ProviderConnection{}
	if category != "llm" && h.Git != nil {
		items, err := h.Git.Connections(ctx, owner)
		if err != nil {
			return nil, problem(http.StatusInternalServerError, "internal_error")
		}
		now := time.Now().UTC()
		for _, c := range items {
			out = append(out, buildGitConnectionView(c, now))
		}
	}
	if category != "git" && h.LLM != nil {
		items, err := h.LLM.ListConnections(ctx, owner)
		if err != nil {
			return nil, failLLMConnection(err)
		}
		for _, c := range items {
			out = append(out, buildLLMConnectionView(c))
		}
	}
	slices.SortFunc(out, func(a, b ProviderConnection) int {
		if a.ProviderID != b.ProviderID {
			return strings.Compare(a.ProviderID, b.ProviderID)
		}
		if a.Name != b.Name {
			return strings.Compare(a.Name, b.Name)
		}
		return strings.Compare(a.ID, b.ID)
	})
	return out, nil
}

func (h *providerHandlers) listConnections(ctx context.Context, in *connectionFilter) (*response[ProviderConnectionList], error) {
	items, err := h.connections(ctx, in.Category)
	if err != nil {
		return nil, err
	}
	return respond(ProviderConnectionList{Connections: items}), nil
}

func (h *providerHandlers) providerConnections(ctx context.Context, id string) ([]ProviderConnection, error) {
	category := providerCategory(id)
	source := category
	if source == "" {
		source = "llm"
	}
	items, err := h.connections(ctx, source)
	if err != nil {
		return nil, err
	}
	items = slices.DeleteFunc(items, func(c ProviderConnection) bool { return c.ProviderID != id })
	if category == "" && len(items) == 0 {
		return nil, problem(http.StatusNotFound, "not_found")
	}
	return items, nil
}

func (h *providerHandlers) listForProvider(ctx context.Context, in *ProviderPath) (*response[ProviderConnectionList], error) {
	items, err := h.providerConnections(ctx, in.Provider)
	if err != nil {
		return nil, err
	}
	return respond(ProviderConnectionList{Connections: items}), nil
}

func (h *providerHandlers) getConnection(ctx context.Context, in *ProviderConnectionPath) (*response[ProviderConnection], error) {
	items, err := h.providerConnections(ctx, in.Provider)
	if err != nil {
		return nil, err
	}
	for _, c := range items {
		if c.ID == in.ConnectionID {
			return respond(c), nil
		}
	}
	return nil, problem(http.StatusNotFound, "not_found")
}
