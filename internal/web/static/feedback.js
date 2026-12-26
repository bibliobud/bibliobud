// Says how every HTMX action ended: "Saving…" when it is slow, "Saved", or
// what went wrong. It listens for HTMX's events on the whole page, so a new
// form with hx-post gets this without doing anything.
//
// The message goes into the form's .form-status element (see book.html), and
// is repeated in the layout's two "announce" elements for screen readers.
(function () {
  "use strict";

  var SLOW_MS = 500; // a save that takes longer shows "Saving…"

  // What we know about each request in flight, keyed by its XMLHttpRequest.
  var requests = new WeakMap();

  // The form's current values as one string, to see whether they changed.
  function values(form) {
    return new URLSearchParams(new FormData(form)).toString();
  }

  // Where the message for a request goes. A swap replaces the form, so this
  // looks everything up again by id.
  function statusFor(req) {
    var form = document.getElementById(req.form.id) || req.form;
    var target = document.getElementById(req.targetID);
    var places = [form, target, req.section];
    for (var i = 0; i < places.length; i++) {
      var found = places[i] && places[i].querySelector(".form-status");
      if (found) {
        return found;
      }
    }
    var status = document.createElement("p");
    status.className = "form-status";
    form.appendChild(status);
    return status;
  }

  // kind is "done", "problem" or "" (still saving).
  function show(status, kind, text, link) {
    status.className = "form-status" + (kind ? " is-" + kind : "");
    status.textContent = text;
    if (link) {
      status.append(" ", link, " in another tab, then save again.");
    }
    document.getElementById("announce-done").textContent = kind === "problem" ? "" : status.textContent;
    document.getElementById("announce-problem").textContent = kind === "problem" ? status.textContent : "";
  }

  function loginLink() {
    var a = document.createElement("a");
    a.href = "/login";
    a.target = "_blank";
    a.textContent = "Log in";
    return a;
  }

  function showProblem(status, code) {
    if (code === 0) {
      show(status, "problem", "Can't reach the server. Nothing you typed is lost; check your connection and try again.");
    } else if (code === 401) {
      show(status, "problem", "You've been signed out.", loginLink());
    } else if (code === 404) {
      show(status, "problem", "This no longer exists. Reload the page.");
    } else if (code === 422) {
      show(status, "problem", "Not saved. Fix the error shown and try again.");
    } else if (code >= 500) {
      show(status, "problem", "Something went wrong on the server. Nothing you typed is lost; try again.");
    } else {
      show(status, "problem", "That didn't work. Reload the page and try again.");
    }
  }

  document.body.addEventListener("htmx:beforeRequest", function (event) {
    var form = event.detail.elt;
    var req = {
      form: form,
      targetID: event.detail.target.id,
      section: form.closest("section"),
      sent: values(form),
      changed: false
    };
    show(statusFor(req), "", "");
    req.timer = setTimeout(function () {
      show(statusFor(req), "", "Saving…");
    }, SLOW_MS);
    requests.set(event.detail.xhr, req);
  });

  // Keep the form as it is if someone went on typing while it was saving.
  // Parts outside the form (hx-select-oob) are still updated.
  document.body.addEventListener("htmx:beforeSwap", function (event) {
    var req = requests.get(event.detail.xhr);
    if (req && event.detail.shouldSwap && values(req.form) !== req.sent) {
      req.changed = true;
      event.detail.swapOverride = "none";
    }
  });

  // Fires after every request, once any swap is done, however it ended.
  document.body.addEventListener("htmx:afterRequest", function (event) {
    var xhr = event.detail.xhr;
    var req = requests.get(xhr);
    if (!req) {
      return;
    }
    clearTimeout(req.timer);
    if (xhr.status >= 200 && xhr.status < 300) {
      if (xhr.getResponseHeader("HX-Redirect")) {
        return; // the browser is on its way to another page
      }
      var saved = req.form.dataset.saved || "Saved";
      if (req.changed) {
        show(statusFor(req), "problem", saved + ", but not what you typed since. Save again.");
      } else {
        show(statusFor(req), "done", saved);
      }
    } else if (xhr.status === 422 && req.changed) {
      // The error came with the form that wasn't swapped in.
      show(statusFor(req), "problem", "Not saved: a value wasn't valid. Check them and save again.");
    } else {
      showProblem(statusFor(req), xhr.status);
    }
    // The pressed button was removed with its target (a deleted copy): move
    // the focus to the section's heading, not to the top of the page.
    if (req.targetID && !document.getElementById(req.targetID) && req.section) {
      req.section.querySelector("h2").focus();
    }
  });

  // "Saved" stops being true once the form is edited again.
  document.body.addEventListener("input", function (event) {
    var form = event.target.form;
    var status = form && form.querySelector(".form-status.is-done");
    if (status) {
      show(status, "", "");
    }
  });
})();
