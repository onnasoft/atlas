package config

import (
	"strconv"
	"time"
)

// Row es un dato de la configuración para mostrar: una etiqueta y su valor.
type Row struct {
	Label string
	Value string
}

// Section agrupa filas de la configuración efectiva.
type Section struct {
	Title string
	Rows  []Row
}

// Sections describe la configuración efectiva de Atlas para la pantalla de ajustes. Los secretos
// (contraseñas, tokens, URL de la base de datos y de NATS) nunca salen: solo se indica si están definidos.
func (c Config) Sections() []Section {
	return []Section{
		{Title: "Server", Rows: []Row{
			{"Address", c.Addr},
			{"Log format", c.LogFormat},
			{"Secure cookies", yesNo(c.CookieSecure)},
		}},
		{Title: "Admin", Rows: []Row{
			{"Username", c.Admin.Username},
			{"Password", configured(c.Admin.PasswordHash != "")},
		}},
		{Title: "Crawler", Rows: []Row{
			{"Enabled", yesNo(c.CrawlEnabled)},
			{"User agent", c.Crawl.UserAgent},
			{"Max depth", strconv.Itoa(c.Crawl.MaxDepth)},
			{"Max pages per host (per run)", strconv.Itoa(c.Crawl.MaxPagesPerHost)},
			{"Delay per host", durationText(c.Crawl.DelayPerHost)},
			{"Workers", strconv.Itoa(c.Crawl.Workers)},
			{"Revisit interval", durationText(c.Crawl.RevisitInterval)},
			{"Max attempts", strconv.Itoa(c.Crawl.MaxAttempts)},
			{"Lease", durationText(c.Crawl.Lease)},
			{"Dispatch batch", strconv.Itoa(c.Crawl.DispatchBatch)},
			{"Skip URLs with query strings", yesNo(c.Crawl.SkipQueryURLs)},
		}},
		{Title: "Services", Rows: []Row{
			{"NATS", configured(c.NATSURL != "")},
			{"Database (PostgreSQL)", configured(c.DatabaseURL != "")},
			{"Storage URL", c.StorageURL},
			{"Storage token", configured(c.StorageToken != "")},
			{"MCP endpoint for agents", configured(c.MCPToken != "")},
		}},
	}
}

func yesNo(b bool) string {
	if b {
		return "yes"
	}
	return "no"
}

// configured devuelve "configured" o "not configured" para los datos sensibles.
func configured(b bool) string {
	if b {
		return "configured"
	}
	return "not configured"
}

func durationText(d time.Duration) string {
	if d == 0 {
		return "0"
	}
	return d.String()
}
