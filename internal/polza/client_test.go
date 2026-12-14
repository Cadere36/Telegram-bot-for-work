package polza

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"pb-bot/internal/metrics"
)

type fakeTransport string

func (f fakeTransport) RoundTrip(*http.Request) (*http.Response, error) {
	return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(string(f)))}, nil
}

func TestGenerationMetricsAndTruncation(t *testing.T) {
	c := New("test", "test")
	ctx, m := metrics.Start(context.Background(), 0)
	c.httpClient.Transport = fakeTransport(`{"usage":{"cost_rub":"0.123","prompt_tokens":12,"completion_tokens":9},"choices":[{"finish_reason":"stop","message":{"content":"готово"}}]}`)
	answer, err := c.AskText(ctx, "", "")
	if err != nil || answer != "готово" || m.Calls != 1 || m.PricedCalls != 1 || m.CostRub != 0.123 || m.PromptTokens != 12 || m.CompletionTokens != 9 {
		t.Fatalf("ответ или метрики: %+v %v", m, err)
	}
	c.httpClient.Transport = fakeTransport(`{"choices":[{"finish_reason":"length","message":{"content":"обрыв"}}]}`)
	if text, err := c.AskText(ctx, "", ""); err == nil || text != "" || m.PricedCalls != 1 || m.Calls != 2 {
		t.Fatal("обрыв принят за успешный ответ или пропущена стоимость")
	}
}

func TestIncompleteEmbeddingBatch(t *testing.T) {
	c := New("test", "")
	c.httpClient.Transport = fakeTransport(`{"data":[{"index":0,"embedding":[1,2]}]}`)
	for _, input := range [][]string{{"один"}, {"один", "два"}} {
		if _, err := c.Embed(context.Background(), input); err == nil {
			t.Fatal("принята неполная партия или неверная размерность")
		}
	}
}
