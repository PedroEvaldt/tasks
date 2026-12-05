// htmx saves the notes and the course progress after a short pause in
// typing. When the page is left before that pause ends, this sends what is
// still unsaved with sendBeacon, which survives the page going away.
//
// Every save, htmx or beacon, carries this page's session and an increasing
// number; the server drops a save older than one it already stored, so a
// slow request can never overwrite newer text.
(function () {
  "use strict";

  var session = Math.random().toString(36).slice(2) + Date.now().toString(36);
  var seq = 0;

  function fields() { return document.querySelectorAll("[data-autosave]"); }

  // flush uses multipart (FormData): text goes as raw UTF-8 instead of
  // percent-encoding, which keeps long notes with accents under the ~64 KB
  // that browsers accept for a beacon. If the beacon is refused, a keepalive
  // fetch is the last attempt.
  function flush() {
    fields().forEach(function (el) {
      // With a save in flight, send even the confirmed value: the user may
      // have gone back to it, and the in-flight save must not win.
      if (el.value === el.dataset.saved && el.dataset.sending === undefined) return;
      var url = el.getAttribute("hx-post");
      var sent = el.value; // only what was sent may be marked saved
      var body = new FormData();
      body.set(el.name, sent);
      body.set("session", session);
      body.set("seq", String(++seq));
      // A queued beacon is not a confirmed save (it can still fail), so the
      // field stays unsaved and is sent again the next time the page hides;
      // repeats are harmless because the server keeps the highest sequence.
      if (navigator.sendBeacon && navigator.sendBeacon(url, body)) return;
      fetch(url, { method: "POST", body: body, credentials: "same-origin", keepalive: true })
        .then(function (r) { if (r.ok) el.dataset.saved = sent; })
        .catch(function () {});
    });
  }

  document.addEventListener("DOMContentLoaded", function () {
    fields().forEach(function (el) { el.dataset.saved = el.value; });
  });
  document.addEventListener("htmx:configRequest", function (e) {
    var el = e.detail.elt;
    if (!el || !el.hasAttribute("data-autosave")) return;
    e.detail.parameters.session = session;
    e.detail.parameters.seq = String(++seq);
    el.dataset.sending = el.value;
  });
  // hx-sync="this:queue last" on the fields keeps one request in flight per
  // field, so "sending" is always that request's value.
  // A value counts as saved only once the server confirms it: a request the
  // browser cancels on navigation is resent by flush (resending is harmless,
  // the server keeps the highest sequence number).
  document.addEventListener("htmx:afterRequest", function (e) {
    var el = e.detail.elt;
    if (!el || !el.hasAttribute("data-autosave")) return;
    if (e.detail.successful) el.dataset.saved = el.dataset.sending;
    delete el.dataset.sending;
  });
  document.addEventListener("visibilitychange", function () {
    if (document.visibilityState === "hidden") flush();
  });
  window.addEventListener("pagehide", flush);
})();
