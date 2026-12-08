package crawler

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"
)

// sitioConRobots sirve un robots.txt con el estado y el cuerpo dados.
func sitioConRobots(t *testing.T, status int, body string) (scheme, host string) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/robots.txt" {
			http.NotFound(w, r)
			return
		}
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	u, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	return u.Scheme, u.Host
}

func TestInspectRobotsResumeLaPolitica(t *testing.T) {
	cuerpo := "User-agent: *\nDisallow: /privado\nCrawl-delay: 2\nSitemap: https://ejemplo.org/sitemap.xml\n"
	scheme, host := sitioConRobots(t, http.StatusOK, cuerpo)

	rep, err := InspectRobots(context.Background(), NewFetcher("AtlasBot/test"), scheme, host, "AtlasBot/test")
	if err != nil {
		t.Fatal(err)
	}
	if rep.Verdict != VerdictRestrict || rep.Status != http.StatusOK {
		t.Errorf("veredicto %q status %d", rep.Verdict, rep.Status)
	}
	if !rep.RootAllowed || rep.Disallows != 1 {
		t.Errorf("raíz permitida %v, reglas %d", rep.RootAllowed, rep.Disallows)
	}
	if rep.CrawlDelay != 2*time.Second {
		t.Errorf("crawl-delay = %v", rep.CrawlDelay)
	}
	if len(rep.Sitemaps) != 1 || rep.Sitemaps[0] != "https://ejemplo.org/sitemap.xml" {
		t.Errorf("sitemaps = %v", rep.Sitemaps)
	}
}

func TestInspectRobotsSinRestricciones(t *testing.T) {
	scheme, host := sitioConRobots(t, http.StatusOK, "User-agent: *\nAllow: /\n")
	rep, err := InspectRobots(context.Background(), NewFetcher("AtlasBot/test"), scheme, host, "AtlasBot/test")
	if err != nil || rep.Verdict != VerdictAllowed || rep.Disallows != 0 {
		t.Errorf("rep = %+v, err = %v", rep, err)
	}
}

func TestInspectRobotsSinArchivoPermiteTodo(t *testing.T) {
	scheme, host := sitioConRobots(t, http.StatusNotFound, "")
	rep, err := InspectRobots(context.Background(), NewFetcher("AtlasBot/test"), scheme, host, "AtlasBot/test")
	if err != nil || rep.Verdict != VerdictNoRobots || !rep.RootAllowed {
		t.Errorf("rep = %+v, err = %v", rep, err)
	}
}

func TestInspectRobotsErrorDelServidorBloquea(t *testing.T) {
	scheme, host := sitioConRobots(t, http.StatusServiceUnavailable, "")
	rep, err := InspectRobots(context.Background(), NewFetcher("AtlasBot/test"), scheme, host, "AtlasBot/test")
	if err != nil || rep.Verdict != VerdictBlocked || rep.RootAllowed {
		t.Errorf("un 5xx debe bloquear el host: rep = %+v, err = %v", rep, err)
	}
}

func TestCheckPublicHostRechazaDireccionesNoPublicas(t *testing.T) {
	ctx := context.Background()
	for _, host := range []string{"localhost", "app.localhost", "127.0.0.1", "127.0.0.1:8080", "10.0.0.5", "192.168.1.10", "169.254.169.254", "0.0.0.0", "[::1]", "[fe80::1]"} {
		if err := CheckPublicHost(ctx, host); err == nil {
			t.Errorf("%q debe rechazarse", host)
		}
	}
	if err := CheckPublicHost(ctx, "8.8.8.8"); err != nil {
		t.Errorf("una IP pública debe aceptarse: %v", err)
	}
	if err := CheckPublicHost(ctx, "[::ffff:127.0.0.1]"); err == nil {
		t.Error("una IPv4 mapeada a loopback debe rechazarse")
	}
}
