package providers

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"
)

type modelPage struct {
	Data   []struct{ ID string }
	Models []struct {
		Name                       string
		SupportedGenerationMethods []string
	}
	HasMore       bool   `json:"has_more"`
	LastID        string `json:"last_id"`
	NextPageToken string
}

// catalog reads the authenticated response and follows bounded, same-endpoint pagination.
func (v *Validator) catalog(ctx context.Context, provider string, req *http.Request, res *http.Response) []string {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	var models []string
	for page := 0; page < 5; page++ {
		var data modelPage
		err := json.NewDecoder(io.LimitReader(res.Body, 2<<20)).Decode(&data)
		if page > 0 {
			res.Body.Close()
		}
		if err != nil {
			break
		}
		for _, m := range data.Data {
			models = append(models, m.ID)
		}
		for _, m := range data.Models {
			if slices.Contains(m.SupportedGenerationMethods, "generateContent") {
				models = append(models, strings.TrimPrefix(m.Name, "models/"))
			}
		}
		query := req.URL.Query()
		switch {
		case provider == Anthropic && data.HasMore && data.LastID != "":
			query.Set("after_id", data.LastID)
		case provider == Gemini && data.NextPageToken != "":
			query.Set("pageToken", data.NextPageToken)
		default:
			return models
		}
		if page == 4 || query.Encode() == req.URL.RawQuery {
			break
		}
		req = req.Clone(ctx)
		req.URL.RawQuery = query.Encode()
		res, err = v.client.Do(req)
		if err != nil {
			break
		}
		if res.StatusCode != http.StatusOK {
			res.Body.Close()
			break
		}
	}
	return models
}
