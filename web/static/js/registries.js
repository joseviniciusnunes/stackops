// Registries privados: credenciais de login.
import { $, esc, toast } from "./utils.js";
import { api } from "./api.js";
import { showView } from "./router.js";

export async function loadRegistriesView() {
  showView("registries");
  try {
    const regs = await api("GET", "/api/registries");
    renderRegistries(regs);
  } catch (e) {
    toast(e.message, "error");
  }
}

function renderRegistries(regs) {
  const body = $("#registries-body");
  body.innerHTML = regs
    .map(
      (r) =>
        '<tr><td>' + esc(r.host) + "</td><td>" + esc(r.username) +
        "</td><td>" + esc(new Date(r.updated_at).toLocaleString("pt-BR")) +
        '</td><td><button class="btn btn-sm btn-danger" data-host="' + esc(r.host) + '">Remove</button></td></tr>'
    )
    .join("");
  $("#registries-empty").classList.toggle("hidden", regs.length > 0);
  body.querySelectorAll("button[data-host]").forEach((b) =>
    b.addEventListener("click", () => deleteRegistry(b.getAttribute("data-host")))
  );
}

export async function saveRegistry(ev) {
  ev.preventDefault();
  const host = $("#registry-host").value.trim();
  const username = $("#registry-username").value.trim();
  const password = $("#registry-password").value;
  const btn = $("#registry-form button[type=submit]");
  btn.disabled = true;
  try {
    await api("POST", "/api/registries", { host, username, password });
    $("#registry-password").value = "";
    toast("Registry authenticated");
    renderRegistries(await api("GET", "/api/registries"));
  } catch (e) {
    toast(e.message, "error");
  } finally {
    btn.disabled = false;
  }
}

async function deleteRegistry(host) {
  if (!confirm('Remove the credentials for "' + host + '"?')) return;
  try {
    await api("DELETE", "/api/registries/" + encodeURIComponent(host));
    toast("Registry removed");
    renderRegistries(await api("GET", "/api/registries"));
  } catch (e) {
    toast(e.message, "error");
  }
}
