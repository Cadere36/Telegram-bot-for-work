package polza

import (
	"context"
	"encoding/json"
	"math"
	"strconv"
	"strings"

	"pb-bot/internal/metrics"
)

type usage struct {
	PromptTokens     int             `json:"prompt_tokens"`
	CompletionTokens int             `json:"completion_tokens"`
	CostRub          json.RawMessage `json:"cost_rub"`
}

func (u usage) record(ctx context.Context) {
	r := metrics.From(ctx)
	r.PromptTokens += u.PromptTokens
	r.CompletionTokens += u.CompletionTokens
	// Провайдер может вернуть стоимость числом или десятичной строкой.
	cost, err := strconv.ParseFloat(strings.Trim(string(u.CostRub), "\""), 64)
	if err == nil && cost >= 0 && !math.IsInf(cost, 0) {
		r.CostRub += cost
		r.PricedCalls++
	}
}
