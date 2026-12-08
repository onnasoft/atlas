package crawler

import (
	"testing"
	"time"
)

func TestLooksRenderedRequiresTextGainAndRatio(t *testing.T) {
	casos := []struct {
		name             string
		estatico, render int
		want             bool
	}{
		{"empty and with rendered text", 0, 500, true},
		{"little static text, a lot rendered", 20, 400, true},
		{"same text", 800, 800, false},
		{"ganancia menor a 200 caracteres", 100, 250, false},
		{"large gain but small ratio", 1000, 1300, false},
	}
	for _, c := range casos {
		if got := looksRendered(c.estatico, c.render); got != c.want {
			t.Errorf("%s: looksRendered(%d, %d) = %v; want %v", c.name, c.estatico, c.render, got, c.want)
		}
	}
}

func TestDecideUsesMajorityOfSamples(t *testing.T) {
	if decide(HostRender{Samples: 3, JSVotes: 2}) != modeJS {
		t.Error("2 of 3 samples with JavaScript must decide js")
	}
	if decide(HostRender{Samples: 3, JSVotes: 1}) != modeStatic {
		t.Error("1 of 3 samples with JavaScript must decide static")
	}
	if decide(HostRender{Samples: 2, JSVotes: 1}) != modeStatic {
		t.Error("a tie must decide static: not rendering is the cheap case")
	}
}

func TestExpiredOnlyExpiresATakenDecision(t *testing.T) {
	now := time.Now()
	after := 30 * 24 * time.Hour
	if !(HostRender{Mode: modeJS, DecidedAt: now.Add(-31 * 24 * time.Hour)}).expired(now, after) {
		t.Error("a decision made 31 days ago must expire with a 30-day limit")
	}
	if (HostRender{Mode: modeJS, DecidedAt: now.Add(-time.Hour)}).expired(now, after) {
		t.Error("a recent decision must not expire")
	}
	if (HostRender{Samples: 2}).expired(now, after) {
		t.Error("a host under observation does not expire: it has no decision")
	}
}
