package routes

import (
	"context"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/onnasoft/atlas/internal/api/handlers"
	"github.com/onnasoft/atlas/internal/api/middleware"
	"github.com/onnasoft/atlas/internal/api/web"
	"github.com/onnasoft/atlas/internal/assistant"
	"github.com/onnasoft/atlas/internal/auth"
	"github.com/onnasoft/atlas/internal/config"
	"github.com/onnasoft/atlas/internal/crawler"
	"github.com/onnasoft/atlas/internal/jobs"
	"github.com/onnasoft/atlas/internal/mcp"
	"github.com/onnasoft/atlas/internal/relevance"
)

// Deps are the dependencies the routes need.
type Deps struct {
	Auth         *auth.Service
	CookieSecure bool
	Crawl        handlers.CrawlAdmin                                 // nil if the crawler is disabled
	Search       handlers.Searcher                                   // nil if storage is not configured
	Judgments    relevance.Store                                     // nil if there is no database
	Candidates   handlers.CandidateReviewer                          // nil if there is no database
	Suggest      func(ctx context.Context) (assistant.Result, error) // nil if the assistant is not configured
	Grades       handlers.GradeSuggester
	Sections     handlers.SectionReader
	Reports      handlers.ReportSnapshots
	Languages    handlers.LanguageLister
	Policy       *assistant.Policy                   // what needs expert review; nil is the standard policy                             // nil if the assistant is not configured
	Fetcher      *crawler.Fetcher                    // downloads robots.txt for the indexing screen
	UserAgent    string                              // the same one the crawler uses
	HostCheck    func(context.Context, string) error // nil: public hosts only (crawler.CheckPublicHost)
	DocIndex     handlers.DocumentIndex              // nil if there is no database
	DocReader    handlers.DocumentReader             // nil if storage is not configured
	Settings     []config.Section                    // effective configuration for the settings screen
	MCPToken     string                              // empty: /mcp is not mounted
}

// Register configures the middleware and all the API and panel routes.
func Register(r *gin.Engine, d Deps) {
	// The logger goes before Recovery so that requests that end in a panic are logged too.
	r.Use(middleware.RequestLogger(), gin.Recovery())

	r.GET("/", handlers.Home)
	r.GET("/health", handlers.Health)
	r.GET("/api/v1/status", handlers.Status)
	r.StaticFS("/static", http.FS(web.StaticFS()))

	// MCP endpoint for agents: only with a configured token and available storage. It does not use a session
	// or CSRF; each request carries the token in Authorization.
	if d.MCPToken != "" && d.Search != nil {
		srv := &mcp.Server{Searcher: d.Search}
		r.POST("/mcp", gin.WrapH(mcp.Authorize(d.MCPToken, srv)))
	}

	// Panel routes: session, CSRF protection and security headers.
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

	rel := &handlers.RelevanceHandler{Searcher: d.Search, Store: d.Judgments, Candidates: d.Candidates, SuggestQueries: d.Suggest, Grades: d.Grades, Sections: d.Sections, Reports: d.Reports, Languages: d.Languages, Policy: d.Policy, Jobs: jobs.New()}
	admin.GET("/relevance", rel.Page)
	admin.POST("/relevance/judgment", rel.Judge)
	admin.POST("/relevance/candidate", rel.Review)
	admin.POST("/relevance/candidate/evaluate", rel.Evaluate)
	admin.GET("/relevance/evaluate-controls", rel.EvaluateControls)
	admin.POST("/relevance/suggest", rel.Suggest)
	admin.POST("/relevance/grades", rel.SuggestGrades)
	admin.POST("/relevance/grades/reset", rel.ResetGrades)
	admin.POST("/relevance/suggestion/accept", rel.AcceptSuggestion)
	admin.POST("/relevance/suggestion/reject", rel.RejectSuggestion)
	admin.GET("/relevance/jobs/:name", rel.JobStatus)
	admin.GET("/relevance/report", rel.Report)

	// Search returns crawled content and requires the same session as the rest of the panel.
	search := &handlers.SearchHandler{Searcher: d.Search}
	app.GET("/api/v1/search", middleware.RequireAPIAuth(), search.Lexical)
}
