// Embeds the YouTube players of a step and keeps each watch position on the
// server, so a video resumes where it stopped, on any device.
(function () {
  "use strict";

  var SAVE_EVERY_MS = 10000;
  var states = [];
  var pending = [];
  var apiRequested = false;

  // Every report carries this page's session and an increasing number, so
  // the server can drop a request that arrives after a newer one.
  // (crypto.randomUUID needs HTTPS, and the UI may run on plain HTTP.)
  var session = Math.random().toString(36).slice(2) + Date.now().toString(36);
  var seq = 0;

  function clock(sec) {
    var h = Math.floor(sec / 3600), m = Math.floor((sec % 3600) / 60), s = sec % 60;
    var pad = function (n) { return (n < 10 ? "0" : "") + n; };
    return h > 0 ? h + ":" + pad(m) + ":" + pad(s) : m + ":" + pad(s);
  }

  function requestAPI() {
    if (apiRequested) return;
    apiRequested = true;
    var previous = window.onYouTubeIframeAPIReady;
    window.onYouTubeIframeAPIReady = function () {
      if (typeof previous === "function") previous();
      pending.splice(0).forEach(function (p) { create(p.el, p.autoplay); });
    };
    var script = document.createElement("script");
    script.src = "https://www.youtube.com/iframe_api";
    script.async = true;
    document.head.appendChild(script);
  }

  // Videos show a thumbnail until needed: only the step's next video (marked
  // data-autoload) and the one the link points at (#r-<id>) load a player
  // with the page; the others load when their thumbnail is clicked.
  function scan(root) {
    var elements = (root || document).querySelectorAll("[data-yt]");
    for (var i = 0; i < elements.length; i++) {
      var el = elements[i];
      if (el.dataset.ytReady) continue;
      el.dataset.ytReady = "1";
      var res = el.closest(".res");
      var targeted = res && location.hash === "#" + res.id;
      if (el.hasAttribute("data-autoload") || targeted) {
        load(el, false);
        if (targeted) res.scrollIntoView({ block: "center" });
      }
      var poster = el.querySelector("[data-yt-play]");
      if (poster) poster.addEventListener("click", load.bind(null, el, true));
    }
  }

  function load(el, autoplay) {
    if (el.dataset.ytLoaded) return;
    el.dataset.ytLoaded = "1";
    var res = el.closest(".res");
    if (res) res.classList.add("is-playing");
    if (window.YT && window.YT.Player) {
      create(el, autoplay);
    } else {
      pending.push({ el: el, autoplay: autoplay });
      requestAPI();
    }
  }

  function create(el, autoplay) {
    var start = parseInt(el.dataset.start, 10) || 0;
    // played stays false until the video really plays, so merely opening a
    // page never reports progress (which would start the step). confirmed
    // is the last position the server acknowledged.
    var state = { el: el, timer: null, confirmed: start, confirmedSeq: 0, inflight: 0, played: false, player: null };
    state.player = new window.YT.Player(el.querySelector(".video-frame"), {
      videoId: el.dataset.videoId,
      playerVars: { start: start, rel: 0, playsinline: 1, autoplay: autoplay ? 1 : 0 },
      events: { onStateChange: function (e) { onStateChange(state, e.data); } }
    });
    states.push(state);
  }

  function onStateChange(state, code) {
    var S = window.YT.PlayerState;
    if (code === S.PLAYING) {
      state.played = true;
      if (!state.timer) state.timer = setInterval(function () { save(state, false); }, SAVE_EVERY_MS);
      return;
    }
    clearInterval(state.timer);
    state.timer = null;
    if (code === S.PAUSED) save(state, false);
    if (code === S.ENDED) save(state, true);
  }

  // snapshot reads the player; it returns null when the video never played
  // or the server already has this position. A position still in flight is
  // sent again if asked: the server keeps the highest sequence number, so a
  // repeat is harmless and a request cancelled by leaving the page is not lost.
  function snapshot(state, ended) {
    var p = state.player;
    if (!state.played || !p || typeof p.getCurrentTime !== "function") return null;
    var duration = Math.floor(p.getDuration() || 0);
    var position = Math.floor(p.getCurrentTime() || 0);
    if (ended && duration > 0) position = duration;
    // With a report in flight, even the confirmed position is sent again:
    // the user may have gone back to it, and the in-flight one must not win.
    if (position === state.confirmed && state.inflight === 0) return null;
    seq += 1;
    return { position: position, duration: duration, seq: seq };
  }

  function confirm(state, snap) {
    if (snap.seq > state.confirmedSeq) {
      state.confirmedSeq = snap.seq;
      state.confirmed = snap.position;
    }
  }

  function body(snap) {
    return new URLSearchParams({
      position: String(snap.position), duration: String(snap.duration),
      session: session, seq: String(snap.seq)
    });
  }

  function save(state, ended) {
    var snap = snapshot(state, ended);
    if (!snap) return;
    state.inflight += 1;
    fetch(state.el.dataset.progressUrl, { method: "POST", body: body(snap), credentials: "same-origin", keepalive: true })
      .then(function (r) { return r.ok ? r.json() : null; })
      .then(function (data) {
        if (!data) return; // not confirmed: the next pause, tick or exit retries
        confirm(state, snap);
        showStatus(state, data, snap.duration);
      })
      .catch(function () {})
      .then(function () { state.inflight -= 1; });
  }

  // flushAll runs when the page is hidden or closed; sendBeacon survives
  // the page going away.
  function flushAll() {
    states.forEach(function (state) {
      var snap = snapshot(state, false);
      // A queued beacon is not a confirmation (delivery can still fail), so
      // the position is sent again the next time the page hides; repeats are
      // harmless because the server keeps the highest sequence number.
      if (snap && navigator.sendBeacon) navigator.sendBeacon(state.el.dataset.progressUrl, body(snap));
    });
  }

  function showStatus(state, data, duration) {
    var res = state.el.closest(".res");
    if (!res) return;
    var label = res.querySelector("[data-yt-status]");
    if (label) {
      label.textContent = data.completed
        ? "✓ assistido"
        : "parou em " + clock(data.position) + (duration ? " de " + clock(duration) : "");
    }
    if (data.completed && !res.classList.contains("is-done")) markDone(res);
  }

  // markDone mirrors what the page shows after a reload once the server
  // marks the video watched: the card dims and its button can undo it.
  function markDone(res) {
    res.classList.add("is-done");
    var form = res.querySelector(".res-toggle");
    if (!form) return;
    var input = form.querySelector("input[name=completed]");
    var button = form.querySelector("button");
    if (input) input.value = "false";
    if (button) {
      button.classList.add("btn-done");
      button.title = "Desmarcar";
      var text = button.querySelector("span");
      if (text) text.textContent = "Concluído";
    }
  }

  document.addEventListener("visibilitychange", function () {
    if (document.visibilityState === "hidden") flushAll();
  });
  window.addEventListener("pagehide", flushAll);
  document.addEventListener("DOMContentLoaded", function () { scan(document); });
  document.addEventListener("htmx:load", function (e) { scan(e.detail.elt); });
})();
