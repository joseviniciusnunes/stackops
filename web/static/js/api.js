// Cliente HTTP da API, com cache simples e tratamento de sessão expirada.
import { state } from "./state.js";
import { showLogin } from "./auth.js";

export async function api(method, url, body) {
  const opts = { method, headers: {} };
  if (body !== undefined) {
    opts.headers["Content-Type"] = "application/json";
    opts.body = JSON.stringify(body);
  }
  const res = await fetch(url, opts);
  if (res.status === 401 && !url.startsWith("/api/auth/")) {
    showLogin();
    throw new Error("session expired");
  }
  if (res.status === 204) return null;
  const data = await res.json().catch(() => ({}));
  if (!res.ok) throw new Error(data.error || "error " + res.status);
  return data;
}

// cachedApi faz cache da resposta por `ttlMs` milissegundos.
// Usado nas rotas que não mudam com frequência (stacks, versão).
export async function cachedApi(url, ttlMs) {
  const entry = state.cache[url];
  if (entry && Date.now() - entry.at < ttlMs) {
    return entry.data;
  }
  const data = await api("GET", url);
  state.cache[url] = { data, at: Date.now() };
  return data;
}

// invalidateCache limpa o cache de uma URL específica (após mutação).
export function invalidateCache(url) {
  delete state.cache[url];
}
