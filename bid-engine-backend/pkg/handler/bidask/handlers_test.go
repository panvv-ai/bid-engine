package bidask

import (
	"strings"
	"testing"

	repollm "bid-engine/pkg/repo/llm"
)

func TestDeriveSessionTitle(t *testing.T) {
	if got := deriveSessionTitle("  帮我评估这个项目能不能投  "); got != "帮我评估这个项目能不能投" {
		t.Fatalf("unexpected short title: %q", got)
	}
	long := strings.Repeat("投标资格评估", 12)
	got := deriveSessionTitle(long)
	if !strings.HasSuffix(got, "…") {
		t.Fatalf("expected truncated ellipsis, got %q", got)
	}
	if len([]rune(got)) != 37 {
		t.Fatalf("expected 37 runes, got %d", len([]rune(got)))
	}
}

func TestNewSessionIDUnique(t *testing.T) {
	a := newSessionID()
	b := newSessionID()
	if !strings.HasPrefix(a, "ask_") || a == b {
		t.Fatalf("unexpected session ids: %q %q", a, b)
	}
}

func TestBidAskLLMModuleRegistered(t *testing.T) {
	if !repollm.IsModuleValid(repollm.ModuleBidAsk) {
		t.Fatalf("expected ModuleBidAsk (%q) to be valid", repollm.ModuleBidAsk)
	}
	if repollm.ModuleNames[repollm.ModuleBidAsk] == "" {
		t.Fatalf("expected non-empty Chinese name for ModuleBidAsk")
	}
}
