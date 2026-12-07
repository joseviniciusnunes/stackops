// Tokens de atualização por stack.
import { $, esc, toast } from "./utils.js";
import { api } from "./api.js";
import { showView } from "./router.js";

export async function loadTokensView() {
  showView("tokens");
  try {
    const stacks = await api("GET", "/api/stacks");
    const sel = $("#token-stack");
    sel.innerHTML = stacks.map((s) => '<option value="' + esc(s.name) + '">' + esc(s.name) + "</option>").join("");
    await refreshTokensTable(stacks);
  } catch (e) {
    toast(e.message, "error");
  }
}

async function refreshTokensTable(stacks) {
  const body = $("#tokens-body");
  const rows = [];
  for (const s of stacks) {
    const tokens = await api("GET", "/api/stacks/" + encodeURIComponent(s.name) + "/tokens");
    tokens.forEach((t) =>
      rows.push(
        '<tr><td>' + esc(t.stack) + "</td><td>" + esc(new Date(t.created_at).toLocaleString("en-US")) +
        '</td><td><button class="btn btn-sm btn-danger" data-id="' + esc(t.id) + '" data-stack="' + esc(t.stack) + '">Revoke</button></td></tr>'
      )
    );
  }
  body.innerHTML = rows.join("");
  $("#tokens-empty").classList.toggle("hidden", rows.length > 0);
  body.querySelectorAll("button").forEach((b) =>
    b.addEventListener("click", () => revokeToken(b.getAttribute("data-stack"), b.getAttribute("data-id")))
  );
}

export async function createToken() {
  const name = $("#token-stack").value;
  if (!name) {
    toast("Create a stack first", "error");
    return;
  }
  try {
    const t = await api("POST", "/api/stacks/" + encodeURIComponent(name) + "/tokens");
    $("#new-token-box").classList.remove("hidden");
    $("#new-token-value").textContent = t.token;
    const stacks = await api("GET", "/api/stacks");
    await refreshTokensTable(stacks);
  } catch (e) {
    toast(e.message, "error");
  }
}

async function revokeToken(stackName, id) {
  if (!confirm("Revoke this token?")) return;
  try {
    await api("DELETE", "/api/stacks/" + encodeURIComponent(stackName) + "/tokens/" + encodeURIComponent(id));
    toast("Token revoked");
    const stacks = await api("GET", "/api/stacks");
    await refreshTokensTable(stacks);
  } catch (e) {
    toast(e.message, "error");
  }
}
