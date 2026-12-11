// Runs on the Udemy course player. It reads the curriculum and your
// completion from the same API the player uses, signed in as you, and hands
// only lecture ids, titles and done/not done to the extension's service
// worker, which sends them to Trilhas. Your Udemy session never leaves Udemy.
(function () {
  "use strict";
  const L = globalThis.TrilhasUdemy;
  const MAX_PAGES = 30;
  let running = null;
  let timer = null;
  let lastPath = location.pathname;

  function cookie(name) {
    const m = document.cookie.match(new RegExp("(?:^|; )" + name + "=([^;]*)"));
    return m ? decodeURIComponent(m[1]) : "";
  }

  // Udemy usually authenticates the API with the session cookie; some
  // accounts also need the access token the site keeps in a cookie.
  function udemyHeaders(extra) {
    const h = Object.assign({ Accept: "application/json, text/plain, */*" }, extra || {});
    const token = cookie("access_token");
    if (token) {
      h.Authorization = "Bearer " + token;
      h["X-Udemy-Authorization"] = "Bearer " + token;
    }
    return h;
  }

  async function getJSON(path) {
    const res = await fetch(path, { credentials: "include", headers: udemyHeaders() });
    if (!res.ok) throw new Error(`a Udemy respondeu ${res.status} em ${path.split("?")[0]}`);
    return res.json();
  }

  function courseIdFromPage() {
    for (const el of document.querySelectorAll("[data-module-args]")) {
      try {
        const args = JSON.parse(el.getAttribute("data-module-args"));
        const id = Number(args.courseId || (args.course && args.course.id));
        if (id > 0) return id;
      } catch {
        // not JSON: keep looking
      }
    }
    const fromBody = Number(document.body && document.body.getAttribute("data-clp-course-id"));
    if (fromBody > 0) return fromBody;
    const m = /"courseId"\s*:\s*(\d+)/.exec(document.documentElement.innerHTML);
    return m ? Number(m[1]) : null;
  }

  async function courseId(slug) {
    const id = courseIdFromPage();
    if (id) return id;
    const data = await getJSON(`/api-2.0/courses/${slug}/?fields[course]=id`);
    if (data && Number(data.id) > 0) return Number(data.id);
    throw new Error("não achei o id do curso nesta página");
  }

  async function curriculum(id) {
    const all = [];
    let path = L.curriculumPath(id);
    for (let page = 0; path && page < MAX_PAGES; page++) {
      const data = await getJSON(path);
      all.push(...(data.results || []));
      path = L.nextPath(data.next, location.origin);
    }
    return all;
  }

  async function markOnUdemy(id, refs) {
    let marked = 0;
    for (const ref of refs) {
      if (ref.type !== "lecture") continue;
      const res = await fetch(L.completePath(id), {
        method: "POST",
        credentials: "include",
        headers: udemyHeaders({ "Content-Type": "application/json", "X-CSRFToken": cookie("csrftoken") }),
        body: JSON.stringify({ lecture_id: ref.id, downloaded: false }),
      });
      if (res.ok) marked++;
      await new Promise((r) => setTimeout(r, 400)); // gentle on Udemy
    }
    return marked;
  }

  function toast(text, isError) {
    const old = document.getElementById("trilhas-udemy-toast");
    if (old) old.remove();
    const el = document.createElement("div");
    el.id = "trilhas-udemy-toast";
    el.textContent = text;
    Object.assign(el.style, {
      position: "fixed", right: "16px", bottom: "16px", zIndex: 2147483647, maxWidth: "360px",
      padding: "10px 14px", borderRadius: "8px", font: "14px/1.4 system-ui, sans-serif",
      color: "#fff", background: isError ? "#9b2c2c" : "#1f2a37", boxShadow: "0 4px 16px rgba(0,0,0,.3)",
    });
    document.body.appendChild(el);
    setTimeout(() => el.remove(), isError ? 10000 : 5000);
  }

  async function syncOnce(quiet) {
    const slug = L.courseSlug(location.pathname);
    if (!slug) throw new Error("abra uma aula do curso na Udemy");
    const id = await courseId(slug);
    const [results, progress] = await Promise.all([curriculum(id), getJSON(L.progressPath(id))]);
    const items = L.buildItems(results, progress);
    if (!items.length) throw new Error("o curso veio sem aulas");
    const answer = await chrome.runtime.sendMessage({ type: "sync", payload: { course_id: id, course_slug: slug, items } });
    if (!answer || !answer.ok) throw new Error((answer && answer.error) || "o Trilhas não respondeu");
    let text = L.summary(answer.result);
    const back = answer.result.complete_on_udemy || [];
    if (answer.pushToUdemy && back.length) {
      const marked = await markOnUdemy(id, back);
      if (marked) text += ` Marquei ${marked} aula(s) na Udemy.`;
    }
    const changed = answer.result.done.length || answer.result.started.length || answer.result.created;
    if (!quiet || changed) toast(text, false);
    return text;
  }

  function sync(quiet) {
    if (!running) {
      running = syncOnce(quiet).catch((err) => {
        const msg = "Trilhas: " + (err && err.message ? err.message : String(err));
        if (!quiet) toast(msg, true);
        throw new Error(msg);
      }).finally(() => { running = null; });
    }
    return running;
  }

  function later(ms) {
    clearTimeout(timer);
    timer = setTimeout(() => sync(true).catch(() => {}), ms);
  }

  // When to sync: on load, when the player moves to another lecture (Udemy
  // marks a video done when it ends), when you tick a lecture in the
  // sidebar, and when you come back to the tab.
  later(4000);
  setInterval(() => {
    if (location.pathname !== lastPath) {
      lastPath = location.pathname;
      later(3000);
    }
  }, 2000);
  document.addEventListener("change", (e) => {
    if (e.target instanceof HTMLInputElement && e.target.type === "checkbox") later(3000);
  }, true);
  document.addEventListener("visibilitychange", () => {
    if (document.visibilityState === "visible") later(2000);
  });

  chrome.runtime.onMessage.addListener((msg, _sender, sendResponse) => {
    if (!msg || msg.type !== "sync-now") return false;
    sync(false).then((text) => sendResponse({ ok: true, text }), (err) => sendResponse({ ok: false, text: err.message }));
    return true;
  });
})();
