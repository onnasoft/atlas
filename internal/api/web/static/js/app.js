// Comportamiento común del panel. Se carga antes de Alpine.js para registrar sus componentes.
(function () {
  "use strict";

  // Envía el token CSRF de la página en todas las peticiones de HTMX.
  document.body.addEventListener("htmx:configRequest", function (evt) {
    var meta = document.querySelector('meta[name="csrf-token"]');
    if (meta && meta.content) {
      evt.detail.headers["X-CSRF-Token"] = meta.content;
    }
  });

  // Por defecto HTMX no muestra las respuestas 4xx. Aquí sí se muestran, porque el servidor
  // devuelve el mensaje de error (por ejemplo, credenciales inválidas) como HTML.
  document.body.addEventListener("htmx:beforeSwap", function (evt) {
    var status = evt.detail.xhr.status;
    if (status >= 400 && status < 500) {
      evt.detail.shouldSwap = true;
      evt.detail.isError = false;
    }
  });

  // Si no hay conexión con el servidor, el login muestra un mensaje en lugar de quedar en silencio.
  document.body.addEventListener("htmx:sendError", function (evt) {
    var target = evt.detail && evt.detail.target;
    if (target && target.id === "login-error") {
      target.innerHTML =
        '<div role="alert" class="mb-5 rounded-lg border border-red-500/40 bg-red-500/10 px-4 py-3 text-sm text-red-200">' +
        "No se pudo conectar con el servidor. Inténtalo de nuevo.</div>";
    }
  });
})();
