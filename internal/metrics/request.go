// Package metrics собирает показатели одной консультации без текста и ID пользователя.
package metrics

import (
	"context"
	"fmt"
	"log"
	"time"
)

// Request заполняется последовательно в горутине обработчика сообщения.
type Request struct {
	Categories       int
	SemanticFailed   bool
	Started          time.Time
	InboundLag       time.Duration
	Mode             string
	Result           string
	Embedding        time.Duration
	SQL              time.Duration
	Lexical          time.Duration
	SearchMode       string
	Generation       time.Duration
	Photo            time.Duration
	Delivery         time.Duration
	CacheHit         bool
	Chunks           int
	Parts            int
	PromptTokens     int
	CompletionTokens int
	Calls            int
	PricedCalls      int
	CostRub          float64
}

type requestKey struct{}

func Start(ctx context.Context, sentAt int) (context.Context, *Request) {
	r := &Request{Started: time.Now(), Mode: "text", Result: "error"}
	if sentAt > 0 {
		r.InboundLag = max(0, r.Started.Sub(time.Unix(int64(sentAt), 0)))
	}
	return context.WithValue(ctx, requestKey{}, r), r
}

// Для индексатора и команд диагностики сбор метрик необязателен.
func From(ctx context.Context) *Request {
	r, _ := ctx.Value(requestKey{}).(*Request)
	if r == nil {
		return &Request{}
	}
	return r
}

func (r *Request) Log() {
	price := "unknown"
	if r.PricedCalls == r.Calls {
		price = fmt.Sprintf("%.6f", r.CostRub)
	}
	log.Printf("consult mode=%s result=%s inbound_lag_ms=%d total_ms=%d "+
		"photo_ms=%d embedding_ms=%d cache_hit=%t sql_ms=%d lexical_ms=%d search=%s categories=%d semantic_failed=%t chunks=%d "+
		"generation_ms=%d delivery_ms=%d parts=%d prompt_tokens=%d completion_tokens=%d "+
		"polza_cost_rub=%s priced_calls=%d/%d",
		r.Mode, r.Result, r.InboundLag.Milliseconds(), time.Since(r.Started).Milliseconds(),
		r.Photo.Milliseconds(), r.Embedding.Milliseconds(), r.CacheHit, r.SQL.Milliseconds(), r.Lexical.Milliseconds(), r.SearchMode, r.Categories, r.SemanticFailed, r.Chunks,
		r.Generation.Milliseconds(), r.Delivery.Milliseconds(), r.Parts, r.PromptTokens, r.CompletionTokens,
		price, r.PricedCalls, r.Calls)
}
