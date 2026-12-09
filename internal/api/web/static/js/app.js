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

  // A judged result moves to the end of the results list, so the first result still to grade is at the top
  // without scrolling. The server already sorts the list this way when the page loads.
  document.body.addEventListener("htmx:afterSettle", function () {
    var list = document.getElementById("results-list");
    if (!list) return;
    Array.prototype.slice.call(list.children).forEach(function (item) {
      var judged = !!item.querySelector('[data-judged="1"]');
      // A result still to grade is highlighted; once a person grades it, it returns to the plain style.
      item.classList.toggle("border-l-amber-400", !judged);
      item.classList.toggle("bg-amber-50", !judged);
      item.classList.toggle("border-l-slate-200", judged);
      item.classList.toggle("bg-white", judged);
      if (judged) list.appendChild(item);
    });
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
