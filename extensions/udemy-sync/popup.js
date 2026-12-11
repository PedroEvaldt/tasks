"use strict";
const $ = (id) => document.getElementById(id);

function render(last) {
  if (!last) return;
  $("last").textContent = last.text;
  $("last").className = last.ok ? "" : "err";
  $("when").textContent = "Última vez: " + new Date(last.at).toLocaleString("pt-BR");
  if (last.url && /^https?:\/\//.test(last.url)) {
    $("track").href = last.url;
    $("track").textContent = last.track ? "Abrir " + last.track : "Abrir a trilha";
    $("track").hidden = false;
  }
}

chrome.storage.local.get({ lastSync: null }).then((s) => render(s.lastSync));
chrome.storage.onChanged.addListener((changes) => {
  if (changes.lastSync) render(changes.lastSync.newValue);
});

$("options").addEventListener("click", (e) => {
  e.preventDefault();
  chrome.runtime.openOptionsPage();
});

$("now").addEventListener("click", async () => {
  $("now").disabled = true;
  $("last").textContent = "Sincronizando…";
  $("last").className = "";
  try {
    const [tab] = await chrome.tabs.query({ active: true, currentWindow: true });
    const res = await chrome.tabs.sendMessage(tab.id, { type: "sync-now" });
    $("last").textContent = res.text;
    $("last").className = res.ok ? "" : "err";
  } catch {
    $("last").textContent = "Abra uma aula do curso na Udemy nesta aba e tente de novo.";
    $("last").className = "err";
  } finally {
    $("now").disabled = false;
  }
});
