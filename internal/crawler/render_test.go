package crawler

import (
	"testing"
	"time"
)

func TestLooksRenderedExigeGananciaDeTextoYProporcion(t *testing.T) {
	casos := []struct {
		name             string
		estatico, render int
		quiero           bool
	}{
		{"vacío y con texto renderizado", 0, 500, true},
		{"poco texto estático, mucho renderizado", 20, 400, true},
		{"mismo texto", 800, 800, false},
		{"ganancia menor a 200 caracteres", 100, 250, false},
		{"ganancia grande pero poca proporción", 1000, 1300, false},
	}
	for _, c := range casos {
		if got := looksRendered(c.estatico, c.render); got != c.quiero {
			t.Errorf("%s: looksRendered(%d, %d) = %v; quiero %v", c.name, c.estatico, c.render, got, c.quiero)
		}
	}
}

func TestDecideUsaLaMayoriaDeMuestras(t *testing.T) {
	if decide(HostRender{Samples: 3, JSVotes: 2}) != modeJS {
		t.Error("2 de 3 muestras con JavaScript deben decidir js")
	}
	if decide(HostRender{Samples: 3, JSVotes: 1}) != modeStatic {
		t.Error("1 de 3 muestras con JavaScript deben decidir static")
	}
	if decide(HostRender{Samples: 2, JSVotes: 1}) != modeStatic {
		t.Error("un empate debe decidir static: no renderizar es el caso barato")
	}
}

func TestExpiredSoloCaducaUnaDecisionTomada(t *testing.T) {
	now := time.Now()
	after := 30 * 24 * time.Hour
	if !(HostRender{Mode: modeJS, DecidedAt: now.Add(-31 * 24 * time.Hour)}).expired(now, after) {
		t.Error("una decisión de hace 31 días debe caducar con 30 días de plazo")
	}
	if (HostRender{Mode: modeJS, DecidedAt: now.Add(-time.Hour)}).expired(now, after) {
		t.Error("una decisión reciente no debe caducar")
	}
	if (HostRender{Samples: 2}).expired(now, after) {
		t.Error("un host en observación no caduca: no tiene decisión")
	}
}
