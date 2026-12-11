// Service worker: the only part that talks to Trilhas. It keeps the
// address and token in chrome.storage.local (this device only) and sends
// them only to that address.
importScripts("lib.js");

const L = self.TrilhasUdemy;
const DEFAULTS = { baseUrl: "", token: "", pushToUdemy: false, lastSync: null };

async function settings() {
  return chrome.storage.local.get(DEFAULTS);
}

async function callTrilhas(method, path, body) {
  const s = await settings();
  const base = L.normalizeBaseURL(s.baseUrl);
  if (!base || !s.token) throw new Error("configure o endereço e o token do Trilhas nas opções da extensão");
  const origin = new URL(base).origin;
  const allowed = await chrome.permissions.contains({ origins: [origin + "/*"] });
  if (!allowed) throw new Error("a extensão ainda não tem permissão para " + origin + "; salve as opções de novo");
  const res = await fetch(base + path, {
    method,
    credentials: "omit",
    headers: { Authorization: "Bearer " + s.token, "Content-Type": "application/json" },
    body: body === undefined ? undefined : JSON.stringify(body),
  });
  let data = null;
  try {
    data = await res.json();
  } catch {
    // keep null
  }
  if (!res.ok) {
    const why = data && data.errors && data.errors.length ? data.errors.join("; ") : "erro " + res.status;
    throw new Error(why);
  }
  return { data, pushToUdemy: !!s.pushToUdemy };
}

async function handle(msg) {
  if (msg.type === "ping") {
    await callTrilhas("GET", "/api/udemy/ping");
    return { ok: true };
  }
  if (msg.type === "sync") {
    try {
      const { data, pushToUdemy } = await callTrilhas("POST", "/api/udemy/sync", msg.payload);
      const lastSync = { at: new Date().toISOString(), ok: true, text: L.summary(data), url: data.url || "", track: data.track_title || "" };
      await chrome.storage.local.set({ lastSync });
      return { ok: true, result: data, pushToUdemy };
    } catch (err) {
      await chrome.storage.local.set({ lastSync: { at: new Date().toISOString(), ok: false, text: err.message } });
      throw err;
    }
  }
  throw new Error("mensagem desconhecida");
}

chrome.runtime.onMessage.addListener((msg, sender, sendResponse) => {
  // Only this extension's own pages and content scripts can send messages.
  if (sender.id !== chrome.runtime.id) return false;
  handle(msg || {}).then(sendResponse, (err) => sendResponse({ ok: false, error: err.message || String(err) }));
  return true;
});
