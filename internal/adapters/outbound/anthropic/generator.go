// Package anthropic implements ports.SQLGenerator with Claude structured outputs.
package anthropic

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	sdk "github.com/anthropics/anthropic-sdk-go"
	"github.com/anthropics/anthropic-sdk-go/option"

	"github.com/Quinos2003/querylens/internal/adapters/outbound/sqlprompt"
	"github.com/Quinos2003/querylens/internal/core/domain"
	"github.com/Quinos2003/querylens/internal/core/ports"
)

type Generator struct {
	client    sdk.Client
	model     string
	maxTokens int64
}

var _ ports.SQLGenerator = (*Generator)(nil)

func New(apiKey, model string, opts ...option.RequestOption) (*Generator, error) {
	if apiKey == "" {
		return nil, fmt.Errorf("anthropic: ANTHROPIC_API_KEY is required")
	}
	opts = append([]option.RequestOption{option.WithAPIKey(apiKey)}, opts...)
	return &Generator{client: sdk.NewClient(opts...), model: model, maxTokens: 16000}, nil
}

func (g *Generator) Generate(ctx context.Context, req ports.GenerateRequest) (domain.GeneratedSQL, error) {
	resp, err := g.client.Messages.New(ctx, sdk.MessageNewParams{
		Model:     g.model,
		MaxTokens: g.maxTokens,
		System:    []sdk.TextBlockParam{{Text: sqlprompt.System}},
		Messages:  []sdk.MessageParam{sdk.NewUserMessage(sdk.NewTextBlock(sqlprompt.Build(req)))},
		OutputConfig: sdk.OutputConfigParam{
			Format: sdk.JSONOutputFormatParam{Schema: sqlprompt.OutputSchema},
		},
	})
	if err != nil {
		var apiErr *sdk.Error
		if errors.As(err, &apiErr) {
			return domain.GeneratedSQL{}, fmt.Errorf("claude: status %d: %w", apiErr.StatusCode, err)
		}
		return domain.GeneratedSQL{}, fmt.Errorf("claude: %w", err)
	}
	switch resp.StopReason {
	case sdk.StopReasonRefusal:
		return domain.GeneratedSQL{}, fmt.Errorf("claude declined the request: %s", resp.StopDetails.Explanation)
	case sdk.StopReasonMaxTokens:
		return domain.GeneratedSQL{}, fmt.Errorf("claude: output truncated at %d tokens", g.maxTokens)
	}

	var text strings.Builder
	for _, block := range resp.Content {
		if t, ok := block.AsAny().(sdk.TextBlock); ok {
			text.WriteString(t.Text)
		}
	}
	var out struct {
		SQL         string   `json:"sql"`
		Explanation string   `json:"explanation"`
		Tables      []string `json:"tables"`
	}
	if err := json.Unmarshal([]byte(text.String()), &out); err != nil {
		return domain.GeneratedSQL{}, fmt.Errorf("claude: decode structured output: %w", err)
	}
	if strings.TrimSpace(out.SQL) == "" {
		return domain.GeneratedSQL{}, fmt.Errorf("claude returned no SQL: %s", out.Explanation)
	}
	return domain.GeneratedSQL{Question: req.Question, SQL: out.SQL, Explanation: out.Explanation, Tables: out.Tables}, nil
}
