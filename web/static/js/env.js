// Editor de variáveis de ambiente (stack.env) com dois modos:
// - campos (chave/valor editáveis diretamente, valor mascarado)
// - arquivo .env (texto livre)
import { $, esc } from "./utils.js";

let envEntries = []; // [{ key, value }]
let getEnvEditor = null; // retorna a instância CodeMirror do .env

export function initEnv(editorGetter) {
  getEnvEditor = editorGetter;

  $("#env-add").addEventListener("click", () => {
    envEntries.push({ key: "", value: "" });
    renderEnvFields();
    applyToEnvFile();
    // foca no campo de chave da última linha
    const rows = $("#env-fields").querySelectorAll(".env-row");
    const lastKey = rows[rows.length - 1].querySelector(".env-key");
    lastKey.focus();
  });

  $("#env-mode-toggle").addEventListener("change", (ev) => {
    setEnvMode(ev.target.checked ? "file" : "fields");
  });
}

export function setEnvMode(mode) {
  const isFile = mode === "file";
  $("#env-mode-toggle").checked = isFile;
  $("#env-mode-label").textContent = isFile ? ".env file" : "Fields";
  $("#env-fields-panel").classList.toggle("hidden", isFile);
  $("#env-file-panel").classList.toggle("hidden", !isFile);
  if (isFile) {
    // reflete o estado dos campos no arquivo antes de mostrar
    applyToEnvFile();
    if (getEnvEditor) getEnvEditor().refresh();
  } else {
    // reflete o conteúdo do arquivo nos campos
    syncEnvFromFile();
  }
}

// Sincroniza os campos a partir do conteúdo atual do .env.
export function syncEnvFromFile() {
  if (!getEnvEditor) return;
  envEntries = parseEnv(getEnvEditor().getValue());
  renderEnvFields();
}

function renderEnvFields() {
  const container = $("#env-fields");
  container.innerHTML = envEntries
    .map(
      (e, i) =>
        `<div class="env-row" data-index="${i}">` +
        `<input type="text" class="env-key" placeholder="KEY" value="${esc(e.key)}" autocomplete="off" name="env-key-${i}" />` +
        `<input type="text" class="env-value env-masked" placeholder="value" value="${esc(e.value)}" autocomplete="off" name="env-value-${i}" />` +
        `<button type="button" class="chip-remove env-reveal" data-index="${i}" aria-label="Reveal value">👁</button>` +
        `<button type="button" class="chip-remove env-remove" data-index="${i}" aria-label="Remove">✕</button>` +
        `</div>`
    )
    .join("");

  // edição direta: atualiza o estado e o arquivo .env
  container.querySelectorAll(".env-key").forEach((input) =>
    input.addEventListener("input", () => {
      const i = Number(input.closest(".env-row").getAttribute("data-index"));
      envEntries[i].key = input.value;
      applyToEnvFile();
    })
  );
  container.querySelectorAll(".env-value").forEach((input) =>
    input.addEventListener("input", () => {
      const i = Number(input.closest(".env-row").getAttribute("data-index"));
      envEntries[i].value = input.value;
      applyToEnvFile();
    })
  );

  // revelar/ocultar valor
  container.querySelectorAll(".env-reveal").forEach((b) =>
    b.addEventListener("click", () => {
      const row = b.closest(".env-row");
      const input = row.querySelector(".env-value");
      const isMasked = input.classList.contains("env-masked");
      input.classList.toggle("env-masked", !isMasked);
      b.textContent = isMasked ? "🙈" : "👁";
    })
  );

  // remover linha
  container.querySelectorAll(".env-remove").forEach((b) =>
    b.addEventListener("click", () => {
      envEntries.splice(Number(b.getAttribute("data-index")), 1);
      renderEnvFields();
      applyToEnvFile();
    })
  );
}

// Aplica os campos no arquivo .env (CodeMirror).
function applyToEnvFile() {
  if (!getEnvEditor) return;
  getEnvEditor().setValue(dumpEnv(envEntries));
}

function parseEnv(text) {
  const entries = [];
  for (const line of (text || "").split("\n")) {
    const trimmed = line.trim();
    if (!trimmed || trimmed.startsWith("#")) continue;
    const idx = trimmed.indexOf("=");
    if (idx === -1) continue;
    const key = trimmed.slice(0, idx).trim();
    let value = trimmed.slice(idx + 1).trim();
    // remove aspas simples/duplas ao redor do valor
    if (
      (value.startsWith('"') && value.endsWith('"')) ||
      (value.startsWith("'") && value.endsWith("'"))
    ) {
      value = value.slice(1, -1);
    }
    entries.push({ key, value });
  }
  return entries;
}

function dumpEnv(entries) {
  return entries
    .filter((e) => e.key.trim() !== "")
    .map((e) => `${e.key}=${e.value}`)
    .join("\n") + (entries.some((e) => e.key.trim() !== "") ? "\n" : "");
}
