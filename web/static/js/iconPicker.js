// Seletor de ícone para a stack: popover com busca e grade de ícones.
import { $, esc } from "./utils.js";
import { ICONS } from "./icons.js";

let selected = "docker"; // slug do ícone selecionado (padrão: docker)

// Renderiza o conteúdo SVG de um ícone: um path simples (path) ou vários
// paths com fill/stroke próprios (paths), como o mascote do Go.
function iconSvg(icon) {
  if (icon.paths) {
    return icon.paths
      .map((p) => {
        const attrs = [];
        if (p.fill) attrs.push(`fill="${esc(p.fill)}"`);
        if (p.stroke) attrs.push(`stroke="${esc(p.stroke)}"`);
        if (p.sw) attrs.push(`stroke-width="${esc(p.sw)}"`);
        attrs.push(`d="${esc(p.d)}"`);
        return `<path ${attrs.join(" ")}/>`;
      })
      .join("");
  }
  return `<path fill="${esc(icon.color)}" d="${esc(icon.path)}"/>`;
}

export function initIconPicker() {
  const trigger = $("#icon-picker-trigger");
  const popover = $("#icon-picker-popover");
  const search = $("#icon-picker-search");
  const grid = $("#icon-picker-grid");

  const renderGrid = (filter) => {
    const q = (filter || "").trim().toLowerCase();
    const entries = Object.entries(ICONS).filter(
      ([slug, icon]) => !q || slug.includes(q) || icon.label.toLowerCase().includes(q)
    );
    const noneOption = q
      ? ""
      : `<button type="button" class="icon-option${selected === "" ? " selected" : ""}" data-slug="" title="No icon">
          <span class="icon-option-none">✕</span>
        </button>`;
    grid.innerHTML = noneOption + entries
      .map(
        ([slug, icon]) => `
        <button type="button" class="icon-option${slug === selected ? " selected" : ""}" data-slug="${esc(slug)}" title="${esc(icon.label)}">
          <svg viewBox="0 0 24 24" aria-hidden="true">${iconSvg(icon)}</svg>
        </button>`
      )
      .join("");
    grid.querySelectorAll(".icon-option").forEach((btn) =>
      btn.addEventListener("click", () => {
        select(btn.getAttribute("data-slug"));
        close();
      })
    );
  };

  const select = (slug) => {
    selected = slug || "";
    const icon = ICONS[selected];
    const preview = $("#icon-picker-preview");
    const label = $("#icon-picker-label");
    if (icon) {
      preview.innerHTML = `<svg viewBox="0 0 24 24" aria-hidden="true">${iconSvg(icon)}</svg>`;
      label.textContent = icon.label;
    } else {
      preview.innerHTML = "";
      label.textContent = "No icon";
    }
  };

  const open = () => {
    popover.classList.remove("hidden");
    trigger.setAttribute("aria-expanded", "true");
    search.value = "";
    renderGrid("");
    search.focus();
  };

  const close = () => {
    popover.classList.add("hidden");
    trigger.setAttribute("aria-expanded", "false");
  };

  trigger.addEventListener("click", () => {
    if (popover.classList.contains("hidden")) open();
    else close();
  });

  search.addEventListener("input", () => renderGrid(search.value));

  // fecha ao clicar fora do popover
  document.addEventListener("click", (ev) => {
    if (!popover.classList.contains("hidden") && !popover.contains(ev.target) && ev.target !== trigger && !trigger.contains(ev.target)) {
      close();
    }
  });

  renderGrid("");
}

// Retorna o slug do ícone selecionado ("" = sem ícone).
export function getSelectedIcon() {
  return selected;
}

// Define o ícone selecionado a partir de um slug salvo.
// Sem slug (stack nova ou sem ícone), usa o Docker como padrão.
export function setSelectedIcon(slug) {
  selected = slug || "docker";
  const icon = ICONS[selected];
  const preview = $("#icon-picker-preview");
  const label = $("#icon-picker-label");
  if (icon) {
    preview.innerHTML = `<svg viewBox="0 0 24 24" aria-hidden="true">${iconSvg(icon)}</svg>`;
    label.textContent = icon.label;
  } else {
    preview.innerHTML = "";
    label.textContent = "No icon";
  }
}