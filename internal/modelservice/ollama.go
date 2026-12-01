package modelservice

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
)

func (c *client) listOllama(ctx context.Context) ([]Model, error) {
	data, _, err := c.request(ctx, http.MethodGet, "/api/tags", nil, "", nil, 0)
	if err != nil {
		return nil, err
	}
	data, err = jsonResponse(data)
	if err != nil {
		return nil, err
	}
	var list struct{ Models json.RawMessage }
	if err := json.Unmarshal(data, &list); err != nil || len(list.Models) == 0 {
		return nil, errors.New("Ollama 模型目录格式无效")
	}
	var tags []struct{ Model, Name string }
	if err := json.Unmarshal(list.Models, &tags); err != nil {
		return nil, errors.New("Ollama 模型目录格式无效")
	}
	models := make([]Model, 0, len(tags))
	seen := make(map[string]bool, len(tags))
	for _, tag := range tags {
		id := tag.Model
		if id == "" {
			id = tag.Name
		}
		if id == "" {
			return nil, errors.New("Ollama 目录返回了无模型 ID 的条目")
		}
		if seen[id] {
			continue
		}
		seen[id] = true
		model, err := c.showOllama(ctx, id)
		if err != nil {
			return nil, fmt.Errorf("读取 Ollama 模型 %q 的元数据失败: %w", id, err)
		}
		models = append(models, model)
	}
	return models, nil
}

func (c *client) showOllama(ctx context.Context, id string) (Model, error) {
	data, _, err := c.postJSON(ctx, "/api/show", map[string]string{"model": id}, 64<<10)
	if err != nil {
		return Model{}, err
	}
	data, err = jsonResponse(data)
	if err != nil {
		return Model{}, err
	}
	var metadata struct {
		ModelInfo    map[string]json.RawMessage `json:"model_info"`
		Capabilities []string
		Parameters   string
	}
	if err := json.Unmarshal(data, &metadata); err != nil {
		return Model{}, errors.New("Ollama 模型元数据格式无效")
	}
	model := Model{ID: id, Capabilities: metadata.Capabilities}
	var architecture string
	if err := json.Unmarshal(metadata.ModelInfo["general.architecture"], &architecture); err == nil && architecture != "" {
		var contextLength int
		if err := json.Unmarshal(metadata.ModelInfo[architecture+".context_length"], &contextLength); err == nil && contextLength > 0 {
			model.ContextWindow = contextLength
		}
	}
	for line := range strings.SplitSeq(metadata.Parameters, "\n") {
		fields := strings.Fields(line)
		if len(fields) == 2 && fields[0] == "num_ctx" {
			if n, err := strconv.Atoi(fields[1]); err == nil && n > 0 {
				model.ConfiguredContext = n
			}
		}
	}
	if metadata.Capabilities != nil {
		vision := slices.Contains(metadata.Capabilities, "vision")
		model.ImageInput = &vision
		if slices.Contains(metadata.Capabilities, "completion") {
			model.InputModalities = []string{"text"}
			model.OutputModalities = []string{"text"}
		}
		if vision {
			model.InputModalities = append(model.InputModalities, "image")
		}
	}
	return model, nil
}

func (c *client) askOllama(ctx context.Context, in askInput) (askReply, error) {
	type message struct {
		Role    string   `json:"role"`
		Content string   `json:"content"`
		Images  []string `json:"images,omitempty"`
	}
	var turns []message
	if in.instruction != "" {
		turns = append(turns, message{Role: "system", Content: in.instruction})
	}
	user := message{Role: "user", Content: in.text}
	if in.image != nil {
		user.Images = []string{in.image.Data}
	}
	turns = append(turns, user)
	body := struct {
		Model    string    `json:"model"`
		Messages []message `json:"messages"`
		Stream   bool      `json:"stream"`
	}{Model: in.model, Messages: turns}
	data, _, err := c.postJSON(ctx, "/api/chat", body, 48<<20)
	if err != nil {
		return askReply{}, err
	}
	var response struct {
		Message    message
		Done       bool
		DoneReason string `json:"done_reason"`
	}
	if err := json.Unmarshal(data, &response); err != nil || !response.Done {
		return askReply{}, errors.New("Ollama 接口未返回完整回复")
	}
	return askReply{response.Message.Content, response.DoneReason == "length"}, nil
}
