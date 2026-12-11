"use strict";
const L = globalThis.TrilhasUdemy;
const $ = (id) => document.getElementById(id);

function show(text, ok) {
  $("status").textContent = text;
  $("status").className = ok ? "ok" : "err";
}

chrome.storage.local.get({ baseUrl: "", token: "", pushToUdemy: false }).then((s) => {
  $("baseUrl").value = s.baseUrl;
  $("token").value = s.token;
  $("pushToUdemy").checked = s.pushToUdemy;
});

$("save").addEventListener("click", async () => {
  const base = L.normalizeBaseURL($("baseUrl").value);
  const token = $("token").value.trim();
  if (!base) return show("Endereço inválido: use https://… (ou http:// na rede local).", false);
  if (token.length < 32) return show("O token tem ao menos 32 caracteres.", false);
  // Ask Chrome for access to this one address only.
  const granted = await chrome.permissions.request({ origins: [new URL(base).origin + "/*"] });
  if (!granted) return show("Sem a permissão para esse endereço a extensão não consegue falar com o Trilhas.", false);
  await chrome.storage.local.set({ baseUrl: base, token, pushToUdemy: $("pushToUdemy").checked });
  $("baseUrl").value = base;
  show("Salvo.", true);
});

$("test").addEventListener("click", async () => {
  show("Testando…", true);
  const res = await chrome.runtime.sendMessage({ type: "ping" });
  if (res && res.ok) show("Conectado ao Trilhas.", true);
  else show("Falhou: " + ((res && res.error) || "sem resposta"), false);
});
