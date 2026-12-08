// Common panel behavior. It loads before Alpine.js to register its components.
(function () {
  "use strict";

  // Sends the page's CSRF token with every HTMX request.
  document.body.addEventListener("htmx:configRequest", function (evt) {
    var meta = document.querySelector('meta[name="csrf-token"]');
    if (meta && meta.content) {
      evt.detail.headers["X-CSRF-Token"] = meta.content;
    }
  });

  // By default HTMX does not show 4xx responses. Here they are shown, because the server
  // returns the error message (for example, invalid credentials) as HTML.
  document.body.addEventListener("htmx:beforeSwap", function (evt) {
    var status = evt.detail.xhr.status;
    if (status >= 400 && status < 500) {
      evt.detail.shouldSwap = true;
      evt.detail.isError = false;
    }
  });

  // If there is no connection to the server, login shows a message instead of staying silent.
  document.body.addEventListener("htmx:sendError", function (evt) {
    var target = evt.detail && evt.detail.target;
    if (target && target.id === "login-error") {
      target.innerHTML =
        '<div role="alert" class="mb-5 rounded-lg border border-red-500/40 bg-red-500/10 px-4 py-3 text-sm text-red-200">' +
        "Could not connect to the server. Please try again.</div>";
    }
  });
})();
