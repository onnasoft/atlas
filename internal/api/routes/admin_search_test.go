package routes_test

import (
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/onnasoft/atlas/internal/api/routes"
)

func TestAdminBusquedaPaginaYResultados(t *testing.T) {
	b := &fakeBusqueda{}
	r := appConRastreador(t, routes.Deps{Search: b})
	cookie, _ := sesionAdmin(t, r)

	page := send(r, http.MethodGet, "/admin/search", nil, nil, cookie)
	if page.Code != http.StatusOK || !strings.Contains(page.Body.String(), `hx-get="/admin/search-results"`) {
		t.Fatalf("página: status %d", page.Code)
	}
	if !strings.Contains(page.Body.String(), `aria-current="page"`) {
		t.Errorf("el enlace de Search debe quedar activo en su propia página")
	}

	rec := send(r, http.MethodGet, "/admin/search-results?q=mundo", nil, nil, cookie)
	body := rec.Body.String()
	if b.consulta.Text != "mundo" || b.consulta.Limit != 20 {
		t.Errorf("consulta enviada al almacenamiento: %+v", b.consulta)
	}
	if !strings.Contains(body, "hola <mark>mundo</mark>") || !strings.Contains(body, "1 result") {
		t.Errorf("resultados: %s", body)
	}
}

func TestAdminBusquedaEscapaElTextoDeLasPaginas(t *testing.T) {
	b := &fakeBusqueda{}
	r := appConRastreador(t, routes.Deps{Search: b})
	cookie, _ := sesionAdmin(t, r)

	// La consulta se muestra escapada y el fragmento solo conserva las marcas <mark>.
	rec := send(r, http.MethodGet, "/admin/search-results?q=%3Cscript%3Ex", nil, nil, cookie)
	if strings.Contains(rec.Body.String(), "<script>x") {
		t.Errorf("la consulta debe escaparse: %s", rec.Body.String())
	}
}

func TestAdminBusquedaFiltraPorIdiomaYModoHibrido(t *testing.T) {
	b := &fakeBusqueda{}
	r := appConRastreador(t, routes.Deps{Search: b, DocIndex: &fakeIndex{items: muestra()}})
	cookie, _ := sesionAdmin(t, r)

	page := send(r, http.MethodGet, "/admin/search?q=guia", nil, nil, cookie)
	if !strings.Contains(page.Body.String(), `<option value="en">en</option>`) || !strings.Contains(page.Body.String(), `<option value="es">es</option>`) {
		t.Errorf("el selector de idioma debe listar los idiomas del índice: %s", page.Body.String())
	}

	rec := send(r, http.MethodGet, "/admin/search-results?q=guia&mode=hybrid&language=es", nil, nil, cookie)
	if !b.hibrida || b.consulta.Language != "es" {
		t.Errorf("hybrid+es: hibrida=%v, consulta %+v", b.hibrida, b.consulta)
	}
	if !strings.Contains(rec.Body.String(), "hybrid, top") || !strings.Contains(rec.Body.String(), "in es") {
		t.Errorf("resultados híbridos: %s", rec.Body.String())
	}

	send(r, http.MethodGet, "/admin/search-results?q=guia&mode=lexical&language=en", nil, nil, cookie)
	if b.hibrida || b.consulta.Language != "en" {
		t.Errorf("lexical+en: hibrida=%v, consulta %+v", b.hibrida, b.consulta)
	}
	// Un modo desconocido usa el léxico.
	send(r, http.MethodGet, "/admin/search-results?q=guia&mode=raro", nil, nil, cookie)
	if b.hibrida {
		t.Errorf("un modo desconocido debe usar el léxico")
	}
}

func TestAdminBusquedaSinConsultaNoLlamaAlAlmacenamiento(t *testing.T) {
	b := &fakeBusqueda{}
	r := appConRastreador(t, routes.Deps{Search: b})
	cookie, _ := sesionAdmin(t, r)

	rec := send(r, http.MethodGet, "/admin/search-results?q=%20%20", nil, nil, cookie)
	if rec.Code != http.StatusOK || b.consulta.Text != "" {
		t.Errorf("consulta vacía: status %d, consulta %+v", rec.Code, b.consulta)
	}
}

func TestAdminBusquedaAvisaSiElAlmacenamientoFalla(t *testing.T) {
	b := &fakeBusqueda{err: errors.New("conexión rechazada")}
	r := appConRastreador(t, routes.Deps{Search: b})
	cookie, _ := sesionAdmin(t, r)

	rec := send(r, http.MethodGet, "/admin/search-results?q=mundo", nil, nil, cookie)
	if !strings.Contains(rec.Body.String(), "Storage did not respond to the search.") {
		t.Errorf("debe avisar del fallo: %s", rec.Body.String())
	}
}

func TestAdminBusquedaSinAlmacenamientoAvisa(t *testing.T) {
	r := appConRastreador(t, routes.Deps{})
	cookie, _ := sesionAdmin(t, r)

	page := send(r, http.MethodGet, "/admin/search", nil, nil, cookie)
	if !strings.Contains(page.Body.String(), "configure storage in atlas.yaml") {
		t.Errorf("sin almacenamiento debe avisar: %s", page.Body.String())
	}
}
