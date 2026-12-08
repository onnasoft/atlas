package routes

import (
	"context"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/onnasoft/atlas/internal/api/handlers"
	"github.com/onnasoft/atlas/internal/api/middleware"
	"github.com/onnasoft/atlas/internal/api/web"
	"github.com/onnasoft/atlas/internal/auth"
	"github.com/onnasoft/atlas/internal/config"
	"github.com/onnasoft/atlas/internal/crawler"
	"github.com/onnasoft/atlas/internal/mcp"
	"github.com/onnasoft/atlas/internal/relevance"
)

// Deps son las dependencias que necesitan las rutas.
type Deps struct {
	Auth         *auth.Service
	CookieSecure bool
	Crawl        handlers.CrawlAdmin                 // nil si el rastreador está desactivado
	Search       handlers.Searcher                   // nil si el almacenamiento no está configurado
	Judgments    relevance.Store                     // nil si no hay base de datos
	Fetcher      *crawler.Fetcher                    // descarga robots.txt para la pantalla de indexación
	UserAgent    string                              // el mismo que usa el rastreador
	HostCheck    func(context.Context, string) error // nil: solo hosts públicos (crawler.CheckPublicHost)
	DocIndex     handlers.DocumentIndex              // nil si no hay base de datos
	DocReader    handlers.DocumentReader             // nil si el almacenamiento no está configurado
	Settings     []config.Section                    // configuración efectiva para la pantalla de ajustes
	MCPToken     string                              // vacío: no se monta /mcp
}

// Register configura el middleware y todas las rutas de la API y del panel.
func Register(r *gin.Engine, d Deps) {
	// El logger va antes de Recovery para registrar también las peticiones que terminan en panic.
	r.Use(middleware.RequestLogger(), gin.Recovery())

	r.GET("/", handlers.Home)
	r.GET("/health", handlers.Health)
	r.GET("/api/v1/status", handlers.Status)
	r.StaticFS("/static", http.FS(web.StaticFS()))

	// Endpoint MCP para agentes: solo con token configurado y almacenamiento disponible. No usa sesión
	// ni CSRF; cada petición lleva el token en Authorization.
	if d.MCPToken != "" && d.Search != nil {
		srv := &mcp.Server{Searcher: d.Search}
		r.POST("/mcp", gin.WrapH(mcp.Authorize(d.MCPToken, srv)))
	}

	// Rutas del panel: sesión, protección CSRF y cabeceras de seguridad.
	auths := &handlers.AuthHandler{Auth: d.Auth, CookieSecure: d.CookieSecure}

	app := r.Group("/",
		middleware.SecurityHeaders(),
		middleware.LoadSession(d.Auth),
		middleware.CSRFProtect(d.Auth),
	)
	app.GET("/login", auths.LoginPage)
	app.POST("/login", auths.Login)
	app.POST("/logout", auths.Logout)

	admin := app.Group("/admin", middleware.RequireAuth())
	admin.GET("", auths.Dashboard)

	crawl := &handlers.CrawlHandler{Crawler: d.Crawl}
	admin.GET("/crawl/seeds", crawl.ListSeeds)
	admin.POST("/crawl/seeds", crawl.AddSeed)
	admin.DELETE("/crawl/seeds/:host", crawl.RemoveSeed)

	docs := &handlers.DocumentsHandler{Index: d.DocIndex, Reader: d.DocReader}
	admin.GET("/documents", docs.Page)
	admin.GET("/documents-list", docs.List)
	admin.GET("/documents/:id", docs.Detail)

	st := &handlers.SettingsHandler{Sections: d.Settings}
	admin.GET("/settings", st.Page)

	as := &handlers.AdminSearchHandler{Searcher: d.Search, Languages: d.DocIndex}
	admin.GET("/search", as.Page)
	admin.GET("/search-results", as.Results)

	cr := &handlers.CrawlersHandler{Crawl: d.Crawl}
	admin.GET("/crawlers", cr.Page)
	admin.GET("/crawlers/list", cr.List)
	admin.POST("/crawlers/stop", cr.Stop)
	admin.POST("/crawlers/revisit", cr.SetRevisit)
	admin.POST("/crawlers/reindex", cr.Reindex)

	ix := &handlers.IndexingHandler{Crawl: d.Crawl, Fetcher: d.Fetcher, UserAgent: d.UserAgent, HostCheck: d.HostCheck}
	admin.GET("/indexing", ix.Page)
	admin.POST("/indexing/robots", ix.Robots)
	admin.POST("/indexing/start", ix.Start)
	admin.GET("/indexing/progress", ix.Progress)

	rel := &handlers.RelevanceHandler{Searcher: d.Search, Store: d.Judgments}
	admin.GET("/relevance", rel.Page)
	admin.POST("/relevance/judgment", rel.Judge)
	admin.GET("/relevance/report", rel.Report)

	// La búsqueda devuelve contenido rastreado y requiere la misma sesión que el resto del panel.
	search := &handlers.SearchHandler{Searcher: d.Search}
	app.GET("/api/v1/search", middleware.RequireAPIAuth(), search.Lexical)
}
