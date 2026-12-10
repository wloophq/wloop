package config

import "testing"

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
