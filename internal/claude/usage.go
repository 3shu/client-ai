package claude

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"

	"github.com/3shu/client-ai/internal/i18n"
	"github.com/3shu/client-ai/internal/storage"
)

// ReadUsage adds up the tokens in the transcript of a subagent and returns
// its last model. The format is not documented, so anything unexpected is an
// error: an unknown consumption must never look like a smaller one. It reads
// nothing else, neither the instructions nor the answers.
func ReadUsage(r io.Reader) (*storage.Usage, string, error) {
	type usage struct {
		Input         *int64 `json:"input_tokens"`
		Output        *int64 `json:"output_tokens"`
		CacheCreation int64  `json:"cache_creation_input_tokens"`
		CacheRead     int64  `json:"cache_read_input_tokens"`
	}
	type line struct {
		Type    string `json:"type"`
		Message struct {
			ID    string `json:"id"`
			Model string `json:"model"`
			Usage *usage `json:"usage"`
		} `json:"message"`
	}
	// A response takes one line per block, each with the usage so far.
	byID := map[string]usage{}
	model := ""
	for dec := json.NewDecoder(r); ; {
		var raw json.RawMessage
		if err := dec.Decode(&raw); err == io.EOF {
			break
		} else if err != nil {
			return nil, "", fmt.Errorf(i18n.T("the transcript cannot be read: %w", "la transcripción no se puede leer: %w"), err)
		}
		var kind struct {
			Type string `json:"type"`
		}
		if json.Unmarshal(raw, &kind) != nil || kind.Type != "assistant" {
			continue // the message of other lines has other shapes
		}
		var l line
		if err := json.Unmarshal(raw, &l); err != nil {
			return nil, "", fmt.Errorf(i18n.T("the transcript does not have the expected format: %w", "la transcripción no tiene el formato esperado: %w"), err)
		}
		m := l.Message
		if m.Model == "<synthetic>" { // written by Claude Code, not by a model
			continue
		}
		u := m.Usage
		if m.ID == "" || u == nil || u.Input == nil || u.Output == nil || *u.Input < 0 || *u.Output < 0 || u.CacheCreation < 0 || u.CacheRead < 0 {
			return nil, "", errors.New(i18n.T("the transcript has an answer without usage", "la transcripción tiene una respuesta sin consumo"))
		}
		byID[m.ID], model = *u, m.Model
	}
	if len(byID) == 0 {
		return nil, "", errors.New(i18n.T("the transcript has no answers", "la transcripción no tiene respuestas"))
	}
	var total storage.Usage
	for _, u := range byID {
		total.Input += *u.Input + u.CacheCreation + u.CacheRead
		total.Output += *u.Output
	}
	return &total, model, nil
}
