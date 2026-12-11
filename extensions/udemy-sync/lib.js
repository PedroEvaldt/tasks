// Pure helpers shared by the content script, the service worker and the
// tests. Nothing here touches the network or the page.
(function (root) {
  "use strict";

  const API = "/api-2.0";

  // What the course player itself loads: the curriculum, in order.
  function curriculumPath(courseId) {
    return `${API}/courses/${courseId}/subscriber-curriculum-items/?page_size=200` +
      "&fields[chapter]=title,object_index" +
      "&fields[lecture]=title,object_index,is_published" +
      "&fields[quiz]=title,object_index,is_published,type" +
      "&caching_intent=True";
  }

  // The learner's completion of the course.
  function progressPath(courseId) {
    return `${API}/users/me/subscribed-courses/${courseId}/progress/` +
      "?fields[course]=completed_lecture_ids,completed_quiz_ids";
  }

  // Where the player posts "lecture completed".
  function completePath(courseId) {
    return `${API}/users/me/subscribed-courses/${courseId}/completed-lectures/`;
  }

  // The course slug from a player URL: /course/<slug>/learn/...
  function courseSlug(pathname) {
    const m = /^\/course\/([a-z0-9][a-z0-9_-]*)\//i.exec(pathname || "");
    return m ? m[1].toLowerCase() : null;
  }

  // buildItems turns the curriculum and the progress into what Trilhas
  // takes: each lecture or quiz with its section and whether it is done.
  function buildItems(results, progress) {
    const doneLectures = new Set((progress && progress.completed_lecture_ids) || []);
    const doneQuizzes = new Set((progress && progress.completed_quiz_ids) || []);
    const items = [];
    let section = "";
    for (const r of results || []) {
      if (!r || typeof r !== "object") continue;
      if (r._class === "chapter") {
        section = String(r.title || "").trim();
        continue;
      }
      if (r._class !== "lecture" && r._class !== "quiz") continue;
      if (r.is_published === false) continue;
      const id = Number(r.id);
      const title = String(r.title || "").trim();
      if (!Number.isSafeInteger(id) || id <= 0 || !title) continue;
      const done = r._class === "lecture" ? doneLectures.has(id) : doneQuizzes.has(id);
      items.push({ type: r._class, id, title, section: section || "Udemy", completed: done });
    }
    return items;
  }

  // nextPath keeps pagination on the same Udemy site.
  function nextPath(next, origin) {
    if (!next) return null;
    try {
      const u = new URL(next, origin);
      return u.origin === origin ? u.pathname + u.search : null;
    } catch {
      return null;
    }
  }

  // normalizeBaseURL checks the Trilhas address typed in the options.
  function normalizeBaseURL(raw) {
    const s = String(raw || "").trim().replace(/\/+$/, "");
    if (!s) return null;
    let u;
    try {
      u = new URL(s);
    } catch {
      return null;
    }
    if (u.protocol !== "https:" && u.protocol !== "http:") return null;
    if (u.username || u.password || u.search || u.hash) return null;
    return u.origin + u.pathname.replace(/\/+$/, "");
  }

  // summary is the one line shown on the page after a sync.
  function summary(res) {
    if (!res) return "Trilhas: sem resposta.";
    const parts = [];
    if (res.done && res.done.length) {
      parts.push(res.done.length === 1 ? `concluiu "${res.done[0]}"` : `concluiu ${res.done.length} passos`);
    }
    if (res.started && res.started.length) {
      parts.push(res.started.length === 1 ? `começou "${res.started[0]}"` : `começou ${res.started.length} passos`);
    }
    if (res.created) parts.push(`${res.created} aula(s) nova(s) viraram passos`);
    if (!parts.length) return "Trilhas: tudo em dia.";
    return "Trilhas: " + parts.join(", ") + ".";
  }

  const api = { curriculumPath, progressPath, completePath, courseSlug, buildItems, nextPath, normalizeBaseURL, summary };
  root.TrilhasUdemy = api;
  if (typeof module !== "undefined" && module.exports) module.exports = api;
})(typeof globalThis !== "undefined" ? globalThis : self);
