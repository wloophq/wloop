package config

import (
	"testing"
	"time"
)

func TestExtractionDefaultsToTheBalancedTierAndItsCaps(t *testing.T) {
	var e SlackExtraction
	if e.TierName() != "balanced" {
		t.Errorf("tier %q, want balanced", e.TierName())
	}
	if e.MaxCallUSD() != 0.30 || e.MaxDayUSD() != 30 {
		t.Errorf("caps per call %v and per day %v, want 0.30 and 30", e.MaxCallUSD(), e.MaxDayUSD())
	}
	e = SlackExtraction{Tier: "fast", PerCallUSD: 0.05, PerDayUSD: 2}
	if e.TierName() != "fast" || e.MaxCallUSD() != 0.05 || e.MaxDayUSD() != 2 {
		t.Errorf("a configured value lost to the default: %q %v %v", e.TierName(), e.MaxCallUSD(), e.MaxDayUSD())
	}
}

func TestExtractionDefaultsAndOffValues(t *testing.T) {
	var e SlackExtraction
	if !e.On() || e.LanguageName() != "English" || e.MaxDayCalls() != 500 || e.QuietFor() != 90*time.Second ||
		e.MaxWaitFor() != 10*time.Minute || e.Window() != 40000 || e.GiveUpAfter() != 3 ||
		e.ContextN() != 10 || e.ContextBudget() != 4000 || e.EscalateOver() != 0 {
		t.Fatalf("defaults %+v", e)
	}
	e = SlackExtraction{ContextMessages: -1, ContextChars: -1, EscalateOverChars: -1}
	if e.ContextN() != 0 || e.ContextBudget() != 0 || e.EscalateOver() != 0 {
		t.Fatalf("off %d %d %d", e.ContextN(), e.ContextBudget(), e.EscalateOver())
	}
}
