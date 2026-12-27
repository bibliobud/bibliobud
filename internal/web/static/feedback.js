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

  // The latest request and the last pressed button of each form.
  var latest = new WeakMap();
  var pressed = new WeakMap();

  // What the form would send now, as one string, to see whether it changed.
  // The pressed button counts: the status buttons differ only in that.
  function values(form) {
    var button = pressed.get(form);
    if (button && button.form !== form) {
      button = null; // removed from the page since; FormData would throw
    }
    return new URLSearchParams(new FormData(form, button)).toString();
  }

  // Where the message goes: the form's own .form-status, or else the element
  // that data-status selects, or else a new one at the end of the form.
  // A swap may have replaced the form, so it is looked up again by id.
  function statusFor(form) {
    var current = document.getElementById(form.id);
    var status = current && current.querySelector(".form-status");
    if (!status && form.dataset.status) {
      status = document.querySelector(form.dataset.status);
    }
    if (!status) {
      status = document.createElement("p");
      status.className = "form-status";
      (current || form).appendChild(status);
    }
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

  // One "Saved" is enough for a group of shelf buttons. Problems stay.
  function clearDone(group) {
    if (group) {
      group.querySelectorAll(".form-status.is-done").forEach(function (status) {
        show(status, "", "");
      });
    }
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
      show(status, "problem", "No answer from the server, so this may not have been saved. Check your connection. What you typed is still here.");
    } else if (code === 401) {
      show(status, "problem", "You've been signed out.", loginLink());
    } else if (code === 404) {
      show(status, "problem", "This no longer exists. Reload the page.");
    } else if (code === 422) {
      show(status, "problem", "Not saved. Fix the error shown and try again.");
    } else if (code >= 500) {
      show(status, "problem", "Something went wrong on the server. Nothing you typed is lost; try again.");
    } else {
      show(status, "problem", "That didn't work. Copy anything you typed, then reload the page and try again.");
    }
  }

  // Capturing (true), to note the button before HTMX acts on the event.
  document.addEventListener("submit", function (event) {
    pressed.set(event.target, event.submitter);
  }, true);

  document.body.addEventListener("htmx:beforeRequest", function (event) {
    var xhr = event.detail.xhr;
    var form = event.detail.elt;
    var target = event.detail.target;
    var req = { form: form, targetID: target.id, sent: values(form), changed: false };
    requests.set(xhr, req);
    latest.set(form, req);
    clearDone(form.closest("fieldset"));
    show(statusFor(form), "", "");
    var timer = setTimeout(function () {
      show(statusFor(form), "", "Saving…");
    }, SLOW_MS);

    // These listen on the request and its target rather than for events on
    // the body: another answer can remove the form while this one is on its
    // way, and events from removed elements don't reach the body.
    target.addEventListener("htmx:beforeSwap", beforeSwap);
    // Fires after every request, once any swap is done, however it ended.
    xhr.addEventListener("loadend", function () {
      clearTimeout(timer);
      showResult(req, xhr);
    });
  });

  function beforeSwap(event) {
    var req = requests.get(event.detail.xhr);
    if (!req) {
      return;
    }
    // If another answer has replaced the target, swap what is there now.
    event.detail.target = document.getElementById(req.targetID) || event.detail.target;
    // Keep the form as it is if someone went on typing, or pressed another
    // button, while it was saving. HTMX sends a second press when the first
    // is done, but only if the form is still there. Parts outside the form
    // (hx-select-oob) are still updated.
    if (event.detail.shouldSwap && values(req.form) !== req.sent) {
      req.changed = true;
      event.detail.swapOverride = "none";
    }
  }

  function showResult(req, xhr) {
    if (xhr.getResponseHeader("HX-Redirect")) {
      return; // the browser is on its way to another page
    }
    if (latest.get(req.form) !== req) {
      return; // the form was sent again; that request will say how it went
    }
    var status = statusFor(req.form);
    if (xhr.status >= 200 && xhr.status < 300) {
      var saved = req.form.dataset.saved || "Saved";
      if (req.changed) {
        show(status, "problem", req.form.dataset.changed || saved + ", but not what you typed since. Save again.");
      } else {
        clearDone(status.closest("fieldset"));
        show(status, "done", saved);
      }
    } else if (xhr.status === 422 && req.changed) {
      // The error came with the form that wasn't swapped in.
      show(status, "problem", "Not saved: a value wasn't valid. Check them and save again.");
    } else {
      showProblem(status, xhr.status);
    }
    // The pressed button is gone (a deleted copy, or "I bought it"): move the
    // focus to the section's heading, not to the top of the page. Leave
    // it alone if the user has gone on to another field.
    var button = pressed.get(req.form);
    var removed = req.targetID && !document.getElementById(req.targetID) ||
      button && button.id && !document.getElementById(button.id);
    if (removed && document.activeElement === document.body) {
      status.closest("section").querySelector("h2").focus();
    }
  }

  // "Saved" stops being true once the form is edited again.
  document.body.addEventListener("input", function (event) {
    var form = event.target.form;
    var status = form && form.querySelector(".form-status.is-done");
    if (status) {
      show(status, "", "");
    }
  });
})();
