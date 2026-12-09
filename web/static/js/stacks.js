// Ciclo de vida das stacks: listagem, editor e terminal de deploy.
import { state } from "./state.js";
import { $, esc, toast } from "./utils.js";
import { api, cachedApi, invalidateCache } from "./api.js";
import { showView } from "./router.js";
import { initEnv, syncEnvFromFile, setEnvMode } from "./env.js";
import { initIconPicker, getSelectedIcon, setSelectedIcon } from "./iconPicker.js";
import { ICONS } from "./icons.js";

const TEMPLATE = `services:
  app:
    image: nginx:alpine
    restart: unless-stopped
    env_file:
      - stack.env
    networks:
      - proxy
    labels:
      - traefik.enable=true
      - traefik.http.routers.my-app.rule=Host(\`my-app.example.com\`)
      - traefik.http.routers.my-app.entrypoints=websecure
      - traefik.http.routers.my-app.tls=true
      - traefik.http.routers.my-app.tls.certresolver=letsencrypt
      - traefik.http.services.my-app.loadbalancer.server.port=80
    logging:
      driver: json-file
      options:
        max-size: 10m
        max-file: "3"

networks:
  proxy:
    external: true
    name: traefik-proxy
`;

export async function loadStacks() {
  showView("stacks");
  const list = $("#stacks-list");
  try {
    const stacks = await cachedApi("/api/stacks", 2000);
    $("#stacks-empty").classList.toggle("hidden", stacks.length > 0);
    list.innerHTML = renderStackList(stacks);
    list.querySelectorAll(".stack-row").forEach((row) => {
      const name = row.getAttribute("data-name");
      row.addEventListener("click", (ev) => {
        const action = ev.target.getAttribute("data-action");
        if (action === "delete") {
          ev.stopPropagation();
          deleteStack(name);
        } else {
          location.hash = "#/edit/" + encodeURIComponent(name);
        }
      });
    });
  } catch (e) {
    toast(e.message, "error");
  }
}

// Renderiza o conteúdo SVG de um ícone: um path simples (path) ou vários
// paths com fill/stroke próprios (paths), como o mascote do Go.
function iconSvg(icon) {
  const viewBox = icon.viewBox || "0 0 24 24";
  let inner;
  if (icon.paths) {
    inner = icon.paths
      .map((p) => {
        const attrs = [];
        if (p.fill) attrs.push(`fill="${esc(p.fill)}"`);
        if (p.stroke) attrs.push(`stroke="${esc(p.stroke)}"`);
        if (p.sw) attrs.push(`stroke-width="${esc(p.sw)}"`);
        attrs.push(`d="${esc(p.d)}"`);
        return `<path ${attrs.join(" ")}/>`;
      })
      .join("");
  } else {
    inner = `<path fill="${esc(icon.color)}" d="${esc(icon.path)}"/>`;
  }
  return `<svg viewBox="${esc(viewBox)}" aria-hidden="true">${inner}</svg>`;
}

// Lista vertical agrupada por categoria. Stacks sem categoria ficam em
// "Uncategorized". Cada linha mostra o estado de execução (running/stopped).
function renderStackList(stacks) {
  const groups = new Map();
  for (const s of stacks) {
    const key = (s.category || "").trim() || "Uncategorized";
    if (!groups.has(key)) groups.set(key, []);
    groups.get(key).push(s);
  }
  const categories = [...groups.keys()].sort((a, b) =>
    a === "Uncategorized" ? 1 : b === "Uncategorized" ? -1 : a.localeCompare(b)
  );

  return categories
    .map((cat) => {
      const rows = groups.get(cat)
        .map((s) => {
          const running = s.running === true;
          const badge = running
            ? '<span class="stack-status-badge running">running</span>'
            : '<span class="stack-status-badge stopped">stopped</span>';
          const icon = ICONS[s.icon] || ICONS.docker;
          const iconHtml = `<span class="stack-row-icon" title="${esc(icon.label)}">${iconSvg(icon)}</span>`;
          return `
          <div class="stack-row" data-name="${esc(s.name)}">
            ${iconHtml}
            <span class="stack-row-name">${esc(s.name)}</span>
            ${badge}
            <span class="stack-row-updated">updated ${esc(new Date(s.updated_at).toLocaleString("en-US"))}</span>
            <span class="stack-row-actions">
              <button class="btn btn-sm" data-action="edit">Edit</button>
              <button class="btn btn-sm btn-danger" data-action="delete">Delete</button>
            </span>
          </div>`;
        })
        .join("");
      return `
        <div class="stack-group">
          <h2 class="stack-group-title">${esc(cat)}</h2>
          <div class="stack-group-list">${rows}</div>
        </div>`;
    })
    .join("");
}

export async function deleteStack(name) {
  if (!confirm('Delete the stack "' + name + '"?\n\nIf it is running, its containers will be stopped before deletion.')) return;
  try {
    await api("DELETE", "/api/stacks/" + encodeURIComponent(name));
    invalidateCache("/api/stacks");
    toast("Stack deleted");
    loadStacks();
  } catch (e) {
    toast(e.message, "error");
  }
}

function ensureEditor() {
  if (state.editor) return;
  state.editor = CodeMirror.fromTextArea($("#editor"), {
    mode: "yaml",
    theme: "material-darker",
    lineNumbers: true,
    indentUnit: 2,
    tabSize: 2,
    lineWrapping: false,
    styleActiveLine: true,
    matchBrackets: true,
  });
  state.envEditor = CodeMirror.fromTextArea($("#env-editor"), {
    mode: "properties",
    theme: "material-darker",
    lineNumbers: true,
    indentUnit: 2,
    tabSize: 2,
    lineWrapping: false,
    styleActiveLine: true,
    placeholder: "MY_VAR=value\nOTHER_VAR=other-value",
  });
  initEnv(() => state.envEditor);
  initIconPicker();
  initFindReplace();
}

// find/replace estilo VS Code: campo de busca em cima, campo de substituição
// embaixo, com navegação entre ocorrências e "Replace All".
function initFindReplace() {
  const panel = $("#find-replace");
  const findInput = $("#fr-find");
  const replaceInput = $("#fr-replace");
  const countEl = $("#fr-count");
  let matches = [];
  let current = -1;

  const open = (focusReplace) => {
    panel.classList.remove("hidden");
    (focusReplace ? replaceInput : findInput).focus();
    (focusReplace ? replaceInput : findInput).select();
  };

  const close = () => {
    panel.classList.add("hidden");
    clearMatches();
    state.editor.focus();
  };

  const clearMatches = () => {
    matches = [];
    current = -1;
    countEl.textContent = "";
    state.editor.getAllMarks().forEach((m) => m.clear());
  };

  const collectMatches = () => {
    clearMatches();
    const query = findInput.value;
    if (!query) return;
    const doc = state.editor;
    const cursor = doc.getSearchCursor(query, { line: 0, ch: 0 }, { caseFold: true });
    while (cursor.findNext()) {
      const from = cursor.from();
      const to = cursor.to();
      matches.push({ from, to });
      doc.markText(from, to, { className: "cm-find-match" });
    }
    countEl.textContent = matches.length ? `${matches.length} match${matches.length > 1 ? "es" : ""}` : "No results";
  };

  const selectMatch = (index) => {
    if (!matches.length) return;
    current = (index + matches.length) % matches.length;
    const m = matches[current];
    state.editor.setSelection(m.from, m.to);
    state.editor.scrollIntoView({ from: m.from, to: m.to }, 40);
    countEl.textContent = `${current + 1}/${matches.length}`;
  };

  const replaceCurrent = () => {
    if (!matches.length) return;
    const m = matches[current];
    state.editor.replaceRange(replaceInput.value, m.from, m.to);
    collectMatches();
    if (matches.length) selectMatch(Math.min(current, matches.length - 1));
  };

  const replaceAll = () => {
    const query = findInput.value;
    if (!query) return;
    const doc = state.editor;
    const cursor = doc.getSearchCursor(query, { line: 0, ch: 0 }, { caseFold: true });
    let count = 0;
    while (cursor.findNext()) {
      cursor.replace(replaceInput.value);
      count++;
    }
    collectMatches();
    toast(`${count} replacement${count !== 1 ? "s" : ""} made`);
  };

  $("#btn-find").addEventListener("click", () => open(false));
  $("#btn-replace").addEventListener("click", () => open(true));
  $("#fr-close").addEventListener("click", close);
  $("#fr-prev").addEventListener("click", () => selectMatch(current - 1));
  $("#fr-next").addEventListener("click", () => selectMatch(current + 1));
  $("#fr-replace-one").addEventListener("click", replaceCurrent);
  $("#fr-replace-all").addEventListener("click", replaceAll);

  findInput.addEventListener("input", () => {
    collectMatches();
    if (matches.length) selectMatch(0);
  });
  findInput.addEventListener("keydown", (ev) => {
    if (ev.key === "Enter") {
      ev.preventDefault();
      if (ev.shiftKey) selectMatch(current - 1);
      else selectMatch(current + 1);
    } else if (ev.key === "Escape") {
      close();
    }
  });
  replaceInput.addEventListener("keydown", (ev) => {
    if (ev.key === "Enter") {
      ev.preventDefault();
      replaceCurrent();
    } else if (ev.key === "Escape") {
      close();
    }
  });

  // Ctrl+F abre busca, Ctrl+H abre substituição (como no VS Code).
  state.editor.addKeyMap({
    "Ctrl-F": () => { open(false); return true; },
    "Ctrl-H": () => { open(true); return true; },
  });
}

export async function showEditor(name, preserveTerminal = false) {
  showView("editor");
  ensureEditor();
  state.currentStack = name;
  if (!preserveTerminal) closeTerminalModal();
  $("#editor-title").textContent = name ? "Stack: " + name : "New Stack";
  setStackPath("");
  $("#field-name").classList.toggle("hidden", !!name);
  $("#btn-down").classList.toggle("hidden", !name);
  $("#btn-rename").classList.toggle("hidden", !name);
  $("#btn-recreate").classList.toggle("hidden", !name);
  $("#status-toggle").classList.toggle("hidden", !name);
  if (name) {
    try {
      const s = await api("GET", "/api/stacks/" + encodeURIComponent(name));
      state.editor.setValue(s.content);
      state.envEditor.setValue(s.env_content || "");
      $("#stack-category").value = s.category || "";
      setSelectedIcon(s.icon);
      setStackPath(s.path);
      setStatusToggle(s.active);
    } catch (e) {
      toast(e.message, "error");
      location.hash = "#/";
    }
  } else {
    $("#stack-name").value = "";
    $("#stack-category").value = "";
    setSelectedIcon("");
    state.editor.setValue(TEMPLATE);
    state.envEditor.setValue("");
  }
  setEnvMode("fields");
  syncEnvFromFile();
  setTimeout(() => { state.editor.refresh(); state.envEditor.refresh(); }, 0);
}

function setStackPath(path) {
  $("#stack-path").textContent = path || "";
  $("#stack-path-info").classList.toggle("hidden", !path);
}

// Normaliza os nomes de router/service do Traefik para o nome da stack,
// evitando conflitos entre stacks que compartilham o mesmo proxy.
function normalizeTraefikLabels(content, name) {
  if (!content || !name) return content;
  return content
    .split("\n")
    .map((line) =>
      line.replace(
        /(traefik\.http\.(?:routers|services)\.)[^.]+(\.)/g,
        (_, prefix, suffix) => prefix + name + suffix
      )
    )
    .join("\n");
}

export async function saveStack() {
  const name = state.currentStack || $("#stack-name").value.trim();
  if (!name) {
    toast("Enter the stack name", "error");
    return;
  }
  if (state.stackActionInProgress) return;
  state.stackActionInProgress = true;
  $("#btn-save-stack").disabled = true;
  $("#btn-apply").disabled = true;
  try {
    const content = normalizeTraefikLabels(state.editor.getValue(), name);
    state.editor.setValue(content);
    const request = {
      name,
      content,
      env_content: state.envEditor.getValue(),
      category: $("#stack-category").value.trim(),
      icon: getSelectedIcon(),
    };
    const saved = state.currentStack
      ? await api("PUT", "/api/stacks/" + encodeURIComponent(name), request)
      : await api("POST", "/api/stacks", request);
    invalidateCache("/api/stacks");
    state.currentStack = name;
    setStackPath(saved.path);
    const editHash = "#/edit/" + encodeURIComponent(name);
    if (location.hash !== editHash) location.hash = editHash;
    toast("Stack saved without running");
  } catch (e) {
    toast(e.message, "error");
  } finally {
    state.stackActionInProgress = false;
    $("#btn-save-stack").disabled = false;
    $("#btn-apply").disabled = false;
  }
}

export async function applyStack() {
  const name = state.currentStack || $("#stack-name").value.trim();
  if (!name) {
    toast("Enter the stack name", "error");
    return;
  }
  if (state.stackActionInProgress) return;
  state.stackActionInProgress = true;
  const content = normalizeTraefikLabels(state.editor.getValue(), name);
  state.editor.setValue(content);
  const envContent = state.envEditor.getValue();
  $("#btn-save-stack").disabled = true;
  $("#btn-apply").disabled = true;
  openTerminalModal("Terminal — apply " + name);
  termLine("system", "$ apply " + name);
  try {
    const saved = state.currentStack
      ? await api("PUT", "/api/stacks/" + encodeURIComponent(name), { name, content, env_content: envContent, category: $("#stack-category").value.trim(), icon: getSelectedIcon() })
      : await api("POST", "/api/stacks", { name, content, env_content: envContent, category: $("#stack-category").value.trim(), icon: getSelectedIcon() });
    state.currentStack = name;
    setStackPath(saved.path);
    const editHash = "#/edit/" + encodeURIComponent(name);
    if (location.hash !== editHash) {
      state.preserveTerminalOnNextRoute = true;
      location.hash = editHash;
    }
    termLine("system", "compose gravado e validado. subindo stack...");
    await api("POST", "/api/stacks/" + encodeURIComponent(name) + "/up");
    startPolling(name);
  } catch (e) {
    termLine("stderr", "error: " + e.message);
    toast(e.message, "error");
  } finally {
    state.stackActionInProgress = false;
    $("#btn-save-stack").disabled = false;
    $("#btn-apply").disabled = false;
  }
}

function setStatusToggle(active) {
  $("#status-checkbox").checked = active;
  const label = $("#status-label");
  label.textContent = active ? "Active" : "Inactive";
  label.className = "toggle-label " + (active ? "active" : "inactive");
}

export async function toggleStatus() {
  if (!state.currentStack) return;
  const active = $("#status-checkbox").checked;
  try {
    await api("PUT", "/api/stacks/" + encodeURIComponent(state.currentStack) + "/status", { active });
    setStatusToggle(active);
    toast(active ? "Stack activated" : "Stack deactivated: deploys will only update the image");
  } catch (e) {
    $("#status-checkbox").checked = !active; // reverte em caso de erro
    toast(e.message, "error");
  }
}

export async function renameStack() {
  if (!state.currentStack) return;
  const newName = prompt(
    "New name for the stack:\n\n(the stack must be stopped — use Down first if it is running)",
    state.currentStack
  );
  if (!newName || newName.trim() === "" || newName.trim() === state.currentStack) return;
  try {
    await api("POST", "/api/stacks/" + encodeURIComponent(state.currentStack) + "/rename", {
      new_name: newName.trim(),
    });
    toast("Stack renamed to " + newName.trim());
    state.currentStack = newName.trim();
    location.hash = "#/edit/" + encodeURIComponent(state.currentStack);
  } catch (e) {
    toast(e.message, "error");
  }
}

export async function downStack() {
  if (!state.currentStack) return;
  if (!confirm('Bring down the stack "' + state.currentStack + '"? (docker compose down)')) return;
  openTerminalModal("Terminal — down " + state.currentStack);
  try {
    await api("POST", "/api/stacks/" + encodeURIComponent(state.currentStack) + "/down");
    startPolling(state.currentStack);
  } catch (e) {
    termLine("stderr", "error: " + e.message);
    toast(e.message, "error");
  }
}

export async function recreateStack() {
  if (!state.currentStack) return;
  if (!confirm('Force recreation of the stack "' + state.currentStack + '"?\n\nThe containers will be brought down and recreated from scratch.')) return;
  openTerminalModal("Terminal — recriar " + state.currentStack);
  try {
    await api("POST", "/api/stacks/" + encodeURIComponent(state.currentStack) + "/recreate");
    startPolling(state.currentStack);
  } catch (e) {
    termLine("stderr", "error: " + e.message);
    toast(e.message, "error");
  }
}

// ---------- terminal ----------
export function openTerminalModal(title) {
  state.logOffset = 0;
  $("#terminal").innerHTML = "";
  $("#terminal-modal-title").textContent = title;
  $("#terminal-modal").classList.remove("hidden");
}

export function closeTerminalModal() {
  stopPolling();
  $("#terminal-modal").classList.add("hidden");
}

export function termLine(stream, line, time) {
  const term = $("#terminal");
  const div = document.createElement("div");
  div.className = "t-" + stream;
  const ts = time ? new Date(time).toLocaleTimeString("pt-BR") : new Date().toLocaleTimeString("pt-BR");
  div.innerHTML = '<span class="t-time">' + ts + "</span>" + esc(line);
  term.appendChild(div);
  term.scrollTop = term.scrollHeight;
}

export function startPolling(name) {
  stopPolling();
  state.pollTimer = setInterval(() => pollLogs(name), 1000);
  pollLogs(name);
}

export function stopPolling() {
  if (state.pollTimer) {
    clearInterval(state.pollTimer);
    state.pollTimer = null;
  }
}

async function pollLogs(name) {
  try {
    const data = await api("GET", "/api/stacks/" + encodeURIComponent(name) + "/logs?offset=" + state.logOffset);
    data.logs.forEach((l) => termLine(l.stream, l.line, l.time));
    state.logOffset = data.next;
    if (!data.status.running && data.logs.length === 0 && data.status.exit_code === -1) {
      stopPolling();
    } else if (!data.status.running) {
      stopPolling();
    }
  } catch (e) {
    stopPolling();
  }
}
