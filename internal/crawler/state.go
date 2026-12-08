package crawler

import (
	"context"
	"errors"
	"time"
)

// State es el estado de una URL dentro del rastreo.
type State string

const (
	StatePending  State = "pending"   // lista para despacharse
	StateInFlight State = "in_flight" // despachada; el intento actual tiene lease
	StateDone     State = "done"      // procesada; se revisitará
	StateFailed   State = "failed"    // error transitorio; reintento con backoff
	StateDead     State = "dead"      // agotó los intentos
	StateSkipped  State = "skipped"   // descartada por política
)

var (
	// ErrNotFound indica que la URL no está registrada.
	ErrNotFound = errors.New("URL no registrada")
	// ErrStaleAttempt indica que el intento ya no es el vigente (el lease venció o hubo otro despacho).
	ErrStaleAttempt = errors.New("intento obsoleto")
)

// Record es el estado persistente de una URL.
type Record struct {
	URL           string
	Host          string
	Depth         int
	Source        string
	State         State
	DispatchID    string    // identificador del despacho vigente; cambia en cada despacho
	Attempts      int       // intentos despachados desde el último éxito
	NextRunAt     time.Time // cuándo puede despacharse (reintento o revisita)
	LastStatus    int       // último código HTTP; 0 si no hubo respuesta
	LastError     string
	ETag          string
	LastModified  string
	LastFetchedAt time.Time // cero si nunca se descargó
}

// Outcome es el resultado de un intento, que el worker guarda al terminar.
type Outcome struct {
	State        State
	NextRunAt    time.Time // solo para done (revisita) y failed (reintento)
	HTTPStatus   int
	Reason       string
	ETag         string
	LastModified string
	FetchedAt    time.Time // cero si el intento no llegó a descargar la página
}

// CrawlState es el contrato de persistencia del rastreo. Las implementaciones deben ser seguras
// para uso concurrente. La cola de trabajo no vive aquí: la transporta NATS JetStream.
// HostSummary resume el estado del rastreo de un host.
type HostSummary struct {
	Host         string
	States       map[string]int // URLs por estado: pending, in_flight, done, failed, dead, skipped
	Documents    int            // documentos guardados cuya URL pertenece al host
	LastActivity time.Time      // última vez que cambió una URL del host; cero si no tiene URLs
}

type CrawlState interface {
	// Discover registra una URL nueva como pending. Una URL ya conocida no cambia; la excepción es una
	// semilla cuyo host fue descartado, que vuelve a pending.
	Discover(ctx context.Context, url, host string, depth int, source string, now time.Time) error

	// ClaimDue pasa hasta limit URLs vencidas a in_flight, con lease hasta now+lease, asigna un nuevo
	// DispatchID a cada una e incrementa su número de intento. Devuelve los registros reclamados.
	ClaimDue(ctx context.Context, now time.Time, lease time.Duration, limit int) ([]Record, error)

	// Get devuelve el registro de una URL, o ErrNotFound.
	Get(ctx context.Context, url string) (Record, error)

	// Complete guarda el resultado del despacho dispatchID. Solo aplica si ese despacho sigue vigente
	// (la URL sigue in_flight con ese DispatchID); si no, devuelve ErrStaleAttempt y no cambia nada.
	Complete(ctx context.Context, url, dispatchID string, out Outcome) error

	// RecoverExpired devuelve a pending las URLs in_flight cuyo lease venció y devuelve cuántas.
	RecoverExpired(ctx context.Context, now time.Time) (int64, error)

	// Summary devuelve el resumen de cada host que tiene URLs o documentos.
	Summary(ctx context.Context) ([]HostSummary, error)

	// SkipHost marca como skipped las URLs de un host que aún no se han procesado.
	SkipHost(ctx context.Context, host string) error

	// ForceRevisit programa para ya las URLs terminadas y borra su ETag, para una descarga completa.
	ForceRevisit(ctx context.Context, now time.Time) (int64, error)
}

// Backoff devuelve la espera antes del siguiente intento tras un fallo transitorio: 30 s, duplicándose
// en cada intento, con tope de 1 h. attempt empieza en 1.
func Backoff(attempt int) time.Duration {
	const base = 30 * time.Second
	const max = time.Hour
	if attempt < 1 {
		attempt = 1
	}
	d := base
	for i := 1; i < attempt; i++ {
		d *= 2
		if d >= max {
			return max
		}
	}
	return d
}
