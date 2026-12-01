package modelservice

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
)

// EnrichLlamaCPPModel obtains the selected instance's context per slot and
// enabled image input without asking a router to load an inactive model.
func EnrichLlamaCPPModel(ctx context.Context, endpoint, key string, model Model, transport http.RoundTripper) Model {
	_, base, err := deploymentCatalogAddress("llamacpp", "", endpoint)
	if err != nil {
		return model
	}
	if strings.EqualFold(strings.TrimSpace(key), "none") {
		key = ""
	}
	c, err := newClient("llamacpp", strings.TrimSuffix(base, "/v1"), key)
	if err != nil {
		return model
	}
	c.http.Transport = transport
	query := url.Values{"model": {model.ID}, "autoload": {"false"}}
	data, _, err := c.request(ctx, http.MethodGet, "/props", query, "", nil, 0)
	if err != nil {
		return model
	}
	var props struct {
		DefaultSettings struct {
			Context int `json:"n_ctx"`
		} `json:"default_generation_settings"`
		Modalities struct {
			Vision *bool `json:"vision"`
		} `json:"modalities"`
	}
	if json.Unmarshal(data, &props) == nil {
		if n := props.DefaultSettings.Context; n >= 4_096 && n <= 4_194_304 {
			model.ConfiguredContext = n
		}
		if props.Modalities.Vision != nil {
			model.ImageInput = props.Modalities.Vision
		}
	}
	return model
}
