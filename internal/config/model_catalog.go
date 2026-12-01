package config

import (
	"context"
	"strings"
	"time"

	"ai-edr/internal/modelservice"
)

type modelCatalogEndpoint struct {
	provider, protocol, url, model, key, proxy string
}

type modelCatalogCapabilities struct {
	endpoint  modelCatalogEndpoint
	context   int
	maxInput  int
	maxOutput int
	vision    string
	source    string
}

func (c Config) catalogEndpoint() modelCatalogEndpoint {
	return modelCatalogEndpoint{
		provider: strings.ToLower(strings.TrimSpace(c.Provider)), protocol: c.EffectiveAPIProtocol(),
		url: c.ApiURL, model: c.ModelName, key: strings.TrimSpace(c.ApiKey), proxy: strings.TrimSpace(c.ControllerProxy),
	}
}

func (c Config) currentModelCatalog() *modelCatalogCapabilities {
	if c.liveModelCatalog == nil {
		return nil
	}
	if c.liveModelCatalog.endpoint != c.catalogEndpoint() {
		// A caller may construct a profile from a base URL without going
		// through InitConfig. Match it against the effective endpoint.
		ApplyProviderDefaults(&c)
		if c.liveModelCatalog.endpoint != c.catalogEndpoint() {
			return nil
		}
	}
	return c.liveModelCatalog
}

// ListModelCatalog uses the configured model endpoint and proxy. Deployment
// queries use the same transport policy as chat and do not follow redirects.
func (c Config) ListModelCatalog(ctx context.Context) ([]modelservice.Model, error) {
	endpoint := c.catalogEndpoint()
	transport := httpTransportForProxy(endpoint.proxy)
	defer transport.CloseIdleConnections()
	return modelservice.ListDeploymentModels(ctx, endpoint.provider, endpoint.protocol, endpoint.url, endpoint.key, transport)
}

// DescribeCatalogModel adds runtime data for the selected llama.cpp model.
func (c Config) DescribeCatalogModel(ctx context.Context, model modelservice.Model) modelservice.Model {
	if !strings.EqualFold(c.Provider, "llamacpp") || model.ID == "" {
		return model
	}
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	endpoint := c.catalogEndpoint()
	transport := httpTransportForProxy(endpoint.proxy)
	defer transport.CloseIdleConnections()
	return modelservice.EnrichLlamaCPPModel(ctx, endpoint.url, endpoint.key, model, transport)
}

// RefreshPrimaryCatalog applies server-reported metadata in memory only.
// Dedicated local providers resolve their loaded instance's actual window.
func (c *Config) RefreshPrimaryCatalog(ctx context.Context) error {
	c.liveModelCatalog = nil
	primary := c.ConfigForModel(c.EffectiveModels()[0])
	if IsLocalProvider(primary.Provider) {
		_, err := ApplyLocalRuntimeContext(ctx, c)
		return err
	}
	mode := strings.ToLower(strings.TrimSpace(primary.VisionMode))
	if primary.ModelName == "" || (primary.ContextWindowTokens > 0 && mode != "" && mode != "auto") {
		return nil
	}
	models, err := primary.ListModelCatalog(ctx)
	if err != nil {
		return err
	}
	model, found := modelservice.FindCatalogModel(models, primary.ModelName)
	if found {
		c.ApplyPrimaryCatalogModel(model)
	}
	return nil
}

// ApplyPrimaryCatalogModel binds the already resolved catalog entry to this
// profile's primary endpoint. An empty entry records missing live metadata.
func (c *Config) ApplyPrimaryCatalogModel(model modelservice.Model) {
	primary := c.ConfigForModel(c.EffectiveModels()[0])
	window := model.ConfiguredContext
	source := "live-catalog"
	switch primary.Provider {
	case string(ProviderLMStudio), string(ProviderLlamaCPP), string(ProviderOllama):
		// A local model's trained window is independent of its loaded slot.
		source = "local-runtime"
	default:
		if window <= 0 {
			window = model.ContextWindow
		}
		if window <= 0 {
			window = model.MaxInputTokens
		}
	}
	if window < 4_096 || window > 4_194_304 {
		window = 0
	}
	c.liveModelCatalog = &modelCatalogCapabilities{
		endpoint: primary.catalogEndpoint(), context: window, maxInput: model.MaxInputTokens, maxOutput: model.MaxOutputTokens,
		vision: modelservice.CatalogVisionMode(model), source: source,
	}
}

// WithPrimaryCatalogObservation copies metadata alone, and only for the
// same effective endpoint, model, credential and proxy.
func (c Config) WithPrimaryCatalogObservation(observed Config) (Config, bool) {
	primary := c.ConfigForModel(c.EffectiveModels()[0])
	if observed.liveModelCatalog == nil || observed.liveModelCatalog.endpoint != primary.catalogEndpoint() {
		return c, false
	}
	c.liveModelCatalog = observed.liveModelCatalog
	return c, true
}
