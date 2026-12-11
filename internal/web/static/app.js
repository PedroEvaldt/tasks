// Dropdown menus are <details class="menu">: close them on a click outside,
// on Escape, and when another one opens.
(function () {
  "use strict";

  function closeAll(except) {
    document.querySelectorAll("details.menu[open]").forEach(function (d) {
      if (d !== except && !d.contains(except)) d.removeAttribute("open");
    });
  }

  document.addEventListener("click", function (e) {
    var inside = e.target.closest && e.target.closest("details.menu");
    closeAll(inside);
  });
  document.addEventListener("keydown", function (e) {
    if (e.key === "Escape") closeAll(null);
  });
  document.addEventListener("toggle", function (e) {
    var d = e.target;
    if (!d.matches || !d.matches("details.menu") || !d.open) return;
    closeAll(d);
    var first = d.querySelector(".menu-form input, .menu-form textarea");
    if (first) first.focus();
  }, true);
})();

// Notes are read as rendered Markdown. "Editar" shows the autosaved
// textarea; "Pronto" waits for the pending save, then shows the notes the
// server holds. Each switch resyncs the textarea with the server, so a note
// Claude appended meanwhile is never overwritten by stale text.
(function () {
  "use strict";

  function sizeToFit(ta) {
    var lines = ta.value.split("\n").length;
    ta.rows = Math.min(30, Math.max(8, lines + 2));
  }

  function settled(ta) {
    return ta.value === ta.dataset.saved && ta.dataset.sending === undefined;
  }

  function load(box) {
    return fetch(box.dataset.notesUrl, { credentials: "same-origin", headers: { "HX-Request": "true" } })
      .then(function (r) { return r.ok ? r.json() : null; })
      .catch(function () { return null; });
  }

  // adopt replaces the textarea with the server's text; only call it when
  // the textarea holds nothing unsaved.
  function adopt(ta, notes) {
    ta.value = notes;
    ta.dataset.saved = notes;
    sizeToFit(ta);
  }

  function startEditing(box) {
    var ta = box.querySelector("textarea");
    box.classList.remove("is-reading");
    box.classList.add("is-editing");
    sizeToFit(ta);
    if (!settled(ta)) { ta.focus(); return; }
    ta.readOnly = true;
    load(box).then(function (data) {
      if (data && settled(ta)) adopt(ta, data.notes);
      ta.readOnly = false;
      ta.focus();
    });
  }

  // whenSettled runs done once every save of the textarea has landed, or
  // giveUp after a while (offline): then the user stays in the editor.
  function whenSettled(ta, done, giveUp) {
    if (settled(ta)) { done(); return; }
    var timer;
    var onAfter = function (e) {
      if (e.detail.elt !== ta || !settled(ta)) return;
      document.removeEventListener("htmx:afterRequest", onAfter);
      clearTimeout(timer);
      done();
    };
    document.addEventListener("htmx:afterRequest", onAfter);
    timer = setTimeout(function () {
      document.removeEventListener("htmx:afterRequest", onAfter);
      giveUp();
    }, 8000);
  }

  function showReading(box) {
    var ta = box.querySelector("textarea");
    var stayEditing = function () { ta.readOnly = false; };
    ta.readOnly = true; // no typing while the view loads
    load(box).then(function (data) {
      if (!data) { stayEditing(); return; } // nothing is lost
      // A debounced save may have started meanwhile: wait for it and load
      // again, so the view never shows text older than the editor.
      if (!settled(ta)) { whenSettled(ta, function () { showReading(box); }, stayEditing); return; }
      ta.readOnly = false;
      adopt(ta, data.notes);
      box.querySelector("[data-notes-view]").innerHTML = data.html;
      box.classList.remove("is-editing");
      box.classList.toggle("is-reading", data.notes.trim() !== "");
    });
  }

  function finishEditing(box) {
    var ta = box.querySelector("textarea");
    if (!settled(ta) && ta.dataset.sending === undefined && window.htmx) window.htmx.trigger(ta, "change");
    whenSettled(ta, function () { showReading(box); }, function () {});
  }

  document.addEventListener("click", function (e) {
    if (!e.target.closest) return;
    var edit = e.target.closest("[data-notes-edit]");
    var done = e.target.closest("[data-notes-done]");
    var box = (edit || done) && (edit || done).closest("[data-notes]");
    if (!box) return;
    if (edit) startEditing(box); else finishEditing(box);
  });
  document.addEventListener("focusin", function (e) {
    var box = e.target.matches && e.target.matches("[data-notes] textarea") && e.target.closest("[data-notes]");
    if (box && !box.classList.contains("is-editing")) box.classList.add("is-editing");
  });
  document.addEventListener("input", function (e) {
    if (e.target.matches && e.target.matches("[data-notes] textarea")) sizeToFit(e.target);
  });
})();

// Forms with data-busy take a while (the Claude API): show a spinner on the
// pressed button and stop a second click from sending them again.
(function () {
  "use strict";
  document.addEventListener("submit", function (e) {
    var form = e.target;
    if (!form.matches || !form.matches("[data-busy]")) return;
    if (form.dataset.sent) { e.preventDefault(); return; }
    form.dataset.sent = "1";
    var label = form.dataset.busy;
    setTimeout(function () {
      document.querySelectorAll("form[data-busy] button").forEach(function (b) { b.disabled = true; });
      var btn = form.querySelector("button");
      if (btn) {
        btn.dataset.label = btn.innerHTML;
        btn.classList.add("is-busy");
        btn.textContent = label;
        var spin = document.createElement("span");
        spin.className = "spinner";
        spin.setAttribute("aria-hidden", "true");
        btn.prepend(spin);
      }
      var note = form.closest("section") && form.closest("section").querySelector("[data-busy-note]");
      if (note) note.classList.add("is-on");
    }, 0);
  });
  // Coming back with the back button restores a page from the cache with
  // the buttons still disabled.
  window.addEventListener("pageshow", function (e) {
    if (!e.persisted) return;
    document.querySelectorAll("form[data-busy]").forEach(function (f) { delete f.dataset.sent; });
    document.querySelectorAll("form[data-busy] button").forEach(function (b) {
      b.disabled = false;
      b.classList.remove("is-busy");
      if (b.dataset.label) { b.innerHTML = b.dataset.label; delete b.dataset.label; }
    });
    document.querySelectorAll("[data-busy-note]").forEach(function (n) { n.classList.remove("is-on"); });
  });
})();
