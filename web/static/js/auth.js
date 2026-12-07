// Autenticação: login, configuração inicial e troca de senha.
import { state } from "./state.js";
import { $, toast } from "./utils.js";
import { api } from "./api.js";
import { route } from "./router.js";
import { stopPolling } from "./stacks.js";
import { stopContainersPolling } from "./containers.js";

export function showLogin() {
  state.loggedIn = false;
  stopPolling();
  stopContainersPolling();
  $("#app-layout").classList.add("hidden");
  $("#view-login").classList.remove("hidden");
  $("#login-form").classList.toggle("hidden", state.setupRequired);
  $("#setup-token-form").classList.toggle("hidden", !state.setupRequired || !!state.setupToken);
  $("#setup-password-form").classList.toggle("hidden", !state.setupRequired || !state.setupToken);
}

export function showApp(username) {
  state.loggedIn = true;
  $("#view-login").classList.add("hidden");
  $("#app-layout").classList.remove("hidden");
  $("#current-user").textContent = "👤 " + username;
  route();
}

export async function doLogin(ev) {
  ev.preventDefault();
  const errEl = $("#login-error");
  errEl.classList.add("hidden");
  try {
    const res = await fetch("/api/auth/login", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({
        username: $("#login-username").value.trim(),
        password: $("#login-password").value,
      }),
    });
    const data = await res.json().catch(() => ({}));
    if (!res.ok) {
      errEl.textContent = data.error || "login failed";
      errEl.classList.remove("hidden");
      return;
    }
    $("#login-password").value = "";
    showApp(data.username);
  } catch (e) {
    errEl.textContent = "connection error";
    errEl.classList.remove("hidden");
  }
}

export async function validateSetupToken(ev) {
  ev.preventDefault();
  const errEl = $("#setup-token-error");
  errEl.classList.add("hidden");
  try {
    const res = await fetch("/api/auth/setup/validate", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ token: $("#setup-token").value.trim() }),
    });
    const data = await res.json().catch(() => ({}));
    if (!res.ok) {
      errEl.textContent = data.error || "invalid token";
      errEl.classList.remove("hidden");
      return;
    }
    state.setupToken = $("#setup-token").value.trim();
    $("#setup-token").value = "";
    $("#setup-password-form").classList.remove("hidden");
    $("#setup-token-form").classList.add("hidden");
    $("#setup-password").focus();
  } catch (e) {
    errEl.textContent = "connection error";
    errEl.classList.remove("hidden");
  }
}

export async function setupAdmin(ev) {
  ev.preventDefault();
  const errEl = $("#setup-password-error");
  errEl.classList.add("hidden");
  try {
    const res = await fetch("/api/auth/setup", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({
        token: state.setupToken,
        password: $("#setup-password").value,
      }),
    });
    const data = await res.json().catch(() => ({}));
    if (!res.ok) {
      errEl.textContent = data.error || "could not set the password";
      errEl.classList.remove("hidden");
      return;
    }
    state.setupRequired = false;
    state.setupToken = "";
    $("#setup-password").value = "";
    showApp(data.username);
  } catch (e) {
    errEl.textContent = "connection error";
    errEl.classList.remove("hidden");
  }
}

export async function doLogout() {
  await fetch("/api/auth/logout", { method: "POST" }).catch(() => {});
  showLogin();
}

export async function changePassword(ev) {
  ev.preventDefault();
  try {
    await api("POST", "/api/auth/password", {
      current_password: $("#pw-current").value,
      new_password: $("#pw-new").value,
    });
    $("#pw-current").value = "";
    $("#pw-new").value = "";
    toast("Password changed");
  } catch (e) {
    toast(e.message, "error");
  }
}
