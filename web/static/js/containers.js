// Containers: listagem com polling e modal de logs em tempo real (SSE).
import { state } from "./state.js";
import { $, esc, toast, fmtBytes, metricCell } from "./utils.js";
import { api } from "./api.js";

export function startContainersPolling() {
  stopContainersPolling();
  state.containersPolling = true;
  state.containersLoaded = false;
  $("#containers-loading").classList.remove("hidden");
  $("#containers-table").classList.add("hidden");
  $("#containers-empty").classList.add("hidden");
  $("#containers-error").classList.add("hidden");
  loadContainers();
}

export function stopContainersPolling() {
  state.containersPolling = false;
  if (state.containersTimer) {
    clearTimeout(state.containersTimer);
    state.containersTimer = null;
  }
}

export async function loadContainers() {
  // agenda o próximo ciclo somente após esta carga terminar: com setInterval,
  // uma resposta lenta (docker stats demora segundos) empilhava requests
  try {
    const all = await api("GET", "/api/containers");
    const containers = state.containersFilter === "running"
      ? all.filter((c) => c.state === "running")
      : all;
    const body = $("#containers-body");
    if (!state.containersLoaded) {
      state.containersLoaded = true;
      $("#containers-loading").classList.add("hidden");
      $("#containers-table").classList.remove("hidden");
    }
    $("#containers-error").classList.add("hidden");
    $("#containers-empty").textContent = state.containersFilter === "running"
      ? "No running containers."
      : "No containers found.";
    $("#containers-empty").classList.toggle("hidden", containers.length > 0);
    body.innerHTML = containers.map((c) => {
      const running = c.state === "running";
      const stateCls = running ? "state-running" : c.state === "exited" ? "state-exited" : "state-other";
      const cpu = running ? metricCell(c.cpu_perc, c.cpu_perc.toFixed(1) + "%") : '<span class="metric">—</span>';
      const mem = running
        ? metricCell(c.mem_perc, fmtBytes(c.mem_used) + " / " + fmtBytes(c.mem_limit))
        : '<span class="metric">—</span>';
      return "<tr>" +
        "<td><strong>" + esc(c.name) + "</strong>" + (c.project ? '<br><span class="metric">' + esc(c.project) + "</span>" : "") + "</td>" +
        '<td><span class="metric">' + esc(c.image) + "</span></td>" +
        '<td><span class="state-badge ' + stateCls + '">' + esc(c.state) + "</span><br>" +
        '<span class="metric">' + esc(c.status) + "</span></td>" +
        "<td>" + cpu + "</td>" +
        "<td>" + mem + "</td>" +
        '<td class="row-actions">' +
        '<button class="btn btn-sm" data-action="logs" data-id="' + esc(c.id) + '" data-name="' + esc(c.name) + '">Logs</button> ' +
        '<button class="btn btn-sm" data-action="restart" data-id="' + esc(c.id) + '"' + (running ? "" : " disabled") + ">↻ Reiniciar</button>" +
        "</td></tr>";
    }).join("");
    body.querySelectorAll("button[data-action]").forEach((b) =>
      b.addEventListener("click", () => {
        if (b.getAttribute("data-action") === "logs") {
          openLogsModal(b.getAttribute("data-id"), b.getAttribute("data-name"));
        } else {
          restartContainer(b.getAttribute("data-id"), b);
        }
      })
    );
  } catch (e) {
    // erro persistente (ex.: sem acesso ao socket do docker): encerra o
    // loading e mostra a causa em vez de girar para sempre
    if (!state.containersLoaded) {
      state.containersLoaded = true;
      $("#containers-loading").classList.add("hidden");
      $("#containers-table").classList.add("hidden");
    }
    const errEl = $("#containers-error");
    errEl.textContent = "Failed to list containers: " + e.message;
    errEl.classList.remove("hidden");
  } finally {
    // próximo ciclo só é agendado depois desta carga terminar e apenas se a
    // view ainda estiver ativa — nunca empilha requests pendentes
    if (state.containersPolling) {
      state.containersTimer = setTimeout(loadContainers, 2000);
    }
  }
}

export async function restartContainer(id, btn) {
  btn.disabled = true;
  try {
    await api("POST", "/api/containers/" + encodeURIComponent(id) + "/restart");
    toast("Container restarted");
    setTimeout(loadContainers, 1500);
  } catch (e) {
    toast(e.message, "error");
    btn.disabled = false;
  }
}

export function closeLogsModal() {
  if (state.logsReconnect) {
    clearTimeout(state.logsReconnect.timer);
    state.logsReconnect.closed = true;
    state.logsReconnect = null;
  }
  if (state.logsSource) {
    state.logsSource.close();
    state.logsSource = null;
  }
  $("#logs-modal").classList.add("hidden");
}

export function openLogsModal(id, name) {
  closeLogsModal();
  $("#logs-modal-title").textContent = "Logs — " + name;
  const term = $("#container-logs");
  term.innerHTML = '<div class="terminal-empty">connecting...</div>';
  $("#logs-modal").classList.remove("hidden");

  // streaming em tempo real via SSE (docker logs -f), com reconexão
  // automática quando a transmissão cai no meio do acompanhamento;
  // começa pelas últimas linhas em vez de despejar o backlog inteiro
  const url = "/api/containers/" + encodeURIComponent(id) + "/logs?follow=1&tail=100";
  const session = { closed: false, timer: null, attempts: 0 };
  state.logsReconnect = session;
  let first = true;
  let pendingChunks = [];
  let renderScheduled = false;
  const currentLines = { stdout: null, stderr: null };
  // estado do início de cada linha em construção: o timestamp do docker
  // pode chegar fatiado entre chunks, então acumulamos até reconhecê-lo
  const lineState = { stdout: null, stderr: null };
  const tsPattern = /^(\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(?:\.\d+)?Z)\s/;
  const tsMaxLen = 32;

  function appendToLine(output, line, text) {
    let state = lineState[output];
    if (!state) {
      state = { pending: "", done: false };
      lineState[output] = state;
    }
    if (state.done) {
      line.appendChild(document.createTextNode(text));
      return;
    }
    state.pending += text;
    const match = tsPattern.exec(state.pending);
    if (match) {
      const span = document.createElement("span");
      span.className = "t-ts";
      span.textContent = match[1];
      line.appendChild(span);
      const rest = state.pending.slice(match[0].length);
      if (rest) line.appendChild(document.createTextNode(rest));
      state.pending = "";
      state.done = true;
      return;
    }
    // ainda pode ser um timestamp incompleto; se já passou do tamanho
    // máximo possível, não é timestamp e liberamos o texto
    if (state.pending.length > tsMaxLen) {
      line.appendChild(document.createTextNode(state.pending));
      state.pending = "";
      state.done = true;
    }
  }

  function flushPending(output, line) {
    const state = lineState[output];
    if (state && !state.done && state.pending) {
      line.appendChild(document.createTextNode(state.pending));
      state.pending = "";
      state.done = true;
    }
  }

  function renderPendingChunks() {
    renderScheduled = false;
    if (session.closed) {
      pendingChunks = [];
      return;
    }
    if (pendingChunks.length === 0) return;
    if (first) {
      term.replaceChildren();
      first = false;
    }
    const fragment = document.createDocumentFragment();
    pendingChunks.forEach(({ stream, chunk }) => {
      const output = stream === "stderr" ? "stderr" : "stdout";
      const parts = chunk.split("\n");
      parts.forEach((part, index) => {
        const endsLine = index < parts.length - 1;
        let line = currentLines[output];
        if (!line && (part.length > 0 || endsLine)) {
          line = document.createElement("div");
          line.className = "t-" + output;
          fragment.appendChild(line);
          currentLines[output] = line;
          lineState[output] = null;
        }
        if (line && part.length > 0) {
          appendToLine(output, line, part);
        }
        if (endsLine) {
          if (line) flushPending(output, line);
          currentLines[output] = null;
          lineState[output] = null;
        }
      });
    });
    pendingChunks = [];
    term.appendChild(fragment);
    while (term.childElementCount > 1000) {
      const firstChild = term.firstElementChild;
      if (currentLines.stdout === firstChild) currentLines.stdout = null;
      if (currentLines.stderr === firstChild) currentLines.stderr = null;
      firstChild.remove();
    }
    if ($("#logs-autoscroll").checked) {
      term.scrollTop = term.scrollHeight;
    }
  }

  function showStreamStatus(message) {
    renderPendingChunks();
    if (first) {
      term.replaceChildren();
      first = false;
    }
    const status = document.createElement("div");
    status.className = "terminal-empty";
    status.textContent = message;
    term.appendChild(status);
    if ($("#logs-autoscroll").checked) {
      term.scrollTop = term.scrollHeight;
    }
  }

  function connect() {
    if (session.closed) return;
    const source = new EventSource(url);
    state.logsSource = source;

    source.onopen = () => {
      if (session.closed || state.logsSource !== source) return;
      session.attempts = 0;
      if (first) {
        term.innerHTML = '<div class="terminal-empty">waiting for logs...</div>';
      }
    };

    source.onmessage = (ev) => {
      let chunk;
      try {
        const data = JSON.parse(ev.data);
        chunk = { stream: data.stream, chunk: data.chunk };
      } catch (e) {
        chunk = { stream: "stdout", chunk: ev.data };
      }
      if (typeof chunk.chunk !== "string") return;
      pendingChunks.push(chunk);
      if (!renderScheduled) {
        renderScheduled = true;
        requestAnimationFrame(renderPendingChunks);
      }
    };

    source.addEventListener("log-error", (ev) => {
      if (session.closed || state.logsSource !== source) return;
      let message = "Could not follow the logs.";
      try {
        message = JSON.parse(ev.data).message || message;
      } catch (e) { /* usa a mensagem padrão */ }
      showStreamStatus(message);
      source.close();
      if (state.logsSource === source) state.logsSource = null;
    });

    source.onerror = () => {
      if (session.closed || state.logsSource !== source) return;
      source.close();
      state.logsSource = null;
      if (first) {
        showStreamStatus("Could not load the logs. Try opening them again.");
        return;
      }
      // queda no meio da transmissão: reconecta sozinho com backoff
      session.attempts += 1;
      const delay = Math.min(1000 * session.attempts, 5000);
      showStreamStatus("Stream interrupted. Reconnecting...");
      session.timer = setTimeout(connect, delay);
    };
  }

  connect();
}
