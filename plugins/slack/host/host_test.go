package host_test

import (
	"context"
	"testing"

	src "github.com/wloophq/wloop/pkg/plugin/source"
	"github.com/wloophq/wloop/plugins/slack/host"
	"github.com/wloophq/wloop/plugins/slack/host/hosttest"
)

func TestAnAskCarriesItsSystemPartAndItsAnswerTheCacheTokens(t *testing.T) {
	h := &hosttest.Host{AskFunc: func(context.Context, src.AskRequest) (src.AskResult, error) {
		return src.AskResult{Text: `{}`, Tokens: 15, CacheReadTokens: 3000, CacheWriteTokens: 800}, nil
	}}
	ans, err := h.Broker().Ask(context.Background(), host.Ask{Tier: host.TierBalanced, System: "rules", Prompt: "p"})
	if err != nil {
		t.Fatal(err)
	}
	if ans.Tokens != 15 || ans.CacheReadTokens != 3000 || ans.CacheWriteTokens != 800 {
		t.Errorf("answer %+v, want 15 tokens, 3000 read from the cache and 800 written to it", ans)
	}
	if asks := h.Asks(); len(asks) != 1 || asks[0].System != "rules" || asks[0].Prompt != "p" {
		t.Errorf("the host was asked %+v, want the system part apart from the prompt", asks)
	}
}
