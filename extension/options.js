"use strict";

const LOOPBACK_HOSTS = new Set(["localhost", "127.0.0.1", "::1", "[::1]"]);

const els = {
  form: document.getElementById("settings"),
  serverUrl: document.getElementById("server-url"),
  serverError: document.getElementById("server-error"),
  extToken: document.getElementById("ext-token"),
  uiLang: document.getElementById("ui-lang"),
  loadQueues: document.getElementById("load-queues"),
  queueList: document.getElementById("queue-list"),
  queueEmpty: document.getElementById("queue-empty"),
  status: document.getElementById("status"),
  openService: document.getElementById("open-service"),
  save: document.querySelector("#settings button[type='submit']")
};

let savedEnabledIds = [];
let savedLang = "auto";
let lastRenderedQueues = [];
let lastRenderedEmptyKey = "settings.not_loaded";
let busy = false;

function normalizeQueues(value) {
  if (!Array.isArray(value)) {
    return [];
  }
  return value
    .filter((queue) => queue && typeof queue.id === "string" && typeof queue.label === "string")
    .map((queue) => ({
      id: queue.id,
      label: queue.label,
      pending: Number.isInteger(queue.pending) ? queue.pending : 0,
      recent: Number.isInteger(queue.recent) ? queue.recent : 0
    }));
}

function normalizeServerUrl(raw) {
  const value = typeof raw === "string" ? raw.trim() : "";
  if (value === "") {
    return { ok: false, code: "settings.err.required" };
  }
  if (!/^https?:\/\//i.test(value)) {
    return { ok: false, code: "settings.err.scheme" };
  }

  let url;
  try {
    url = new URL(value);
  } catch {
    return { ok: false, code: "settings.err.invalid" };
  }

  if (url.protocol !== "http:" && url.protocol !== "https:") {
    return { ok: false, code: "settings.err.scheme" };
  }
  if (url.username !== "" || url.password !== "") {
    return { ok: false, code: "settings.err.credentials" };
  }
  if (url.search !== "" || value.includes("?")) {
    return { ok: false, code: "settings.err.query" };
  }
  if (url.hash !== "" || value.includes("#")) {
    return { ok: false, code: "settings.err.fragment" };
  }
  if (url.pathname !== "/") {
    return { ok: false, code: "settings.err.path" };
  }

  return {
    ok: true,
    url: url.origin,
    insecure: url.protocol === "http:" && !LOOPBACK_HOSTS.has(url.hostname.toLowerCase())
  };
}

function showStatus(message, state) {
  els.status.textContent = message;
  els.status.dataset.state = state;
  els.status.hidden = false;
}

function hideStatus() {
  els.status.textContent = "";
  els.status.hidden = true;
  delete els.status.dataset.state;
}

function showServerError(message) {
  hideStatus();
  els.serverError.textContent = message;
  els.serverError.hidden = false;
  els.serverUrl.setAttribute("aria-describedby", "server-error");
  els.serverUrl.setAttribute("aria-invalid", "true");
}

function hideServerError() {
  els.serverError.textContent = "";
  els.serverError.hidden = true;
  els.serverUrl.removeAttribute("aria-describedby");
  els.serverUrl.removeAttribute("aria-invalid");
}

function setBusy(value) {
  busy = value;
  els.loadQueues.disabled = value;
  els.save.disabled = value;
  els.form.setAttribute("aria-busy", String(value));
}

function updateServiceLink() {
  const result = normalizeServerUrl(els.serverUrl.value);
  if (result.ok) {
    els.openService.setAttribute("href", result.url);
    els.openService.removeAttribute("aria-disabled");
    return;
  }
  els.openService.removeAttribute("href");
  els.openService.setAttribute("aria-disabled", "true");
}

function checkedQueueIds() {
  const ids = [];
  for (const checkbox of els.queueList.querySelectorAll("input[type='checkbox']")) {
    if (checkbox.checked) {
      ids.push(checkbox.value);
    }
  }
  return ids;
}

function renderQueues(queues, checkedIds, emptyKey) {
  lastRenderedQueues = queues;
  lastRenderedEmptyKey = emptyKey;

  const checked = new Set(checkedIds);
  const fragment = document.createDocumentFragment();

  for (const queue of queues) {
    const option = document.createElement("label");
    option.className = "queue-option";

    const checkbox = document.createElement("input");
    checkbox.type = "checkbox";
    checkbox.value = queue.id;
    checkbox.checked = checked.has(queue.id);

    const label = document.createElement("span");
    label.className = "queue-option__label";
    label.textContent = queue.label;

    const count = document.createElement("span");
    count.className = "queue-option__count";
    count.textContent = I18N.t("settings.queue_count", { count: queue.pending });

    option.append(checkbox, label, count);
    fragment.append(option);
  }

  els.queueList.replaceChildren(fragment);
  els.queueEmpty.textContent = I18N.t(emptyKey);
  els.queueEmpty.hidden = queues.length > 0;
}

function validatedServerUrl() {
  const result = normalizeServerUrl(els.serverUrl.value);
  if (!result.ok) {
    showServerError(I18N.t(result.code));
    els.serverUrl.focus();
    updateServiceLink();
    return null;
  }
  hideServerError();
  return result;
}

async function handleLoadQueues() {
  if (busy) {
    return;
  }
  const normalized = validatedServerUrl();
  if (!normalized) {
    return;
  }

  const firstRender = els.queueList.childElementCount === 0;
  const checked = new Set(checkedQueueIds());
  if (firstRender) {
    for (const id of savedEnabledIds) {
      checked.add(id);
    }
  }

  els.serverUrl.value = normalized.url;
  els.extToken.value = els.extToken.value.trim();
  updateServiceLink();
  hideStatus();
  setBusy(true);

  try {
    try {
      await browser.storage.local.set({
        serverUrl: normalized.url,
        extToken: els.extToken.value
      });
    } catch {
      showStatus(I18N.t("settings.save_failed"), "error");
      els.status.scrollIntoView({ block: "nearest" });
      return;
    }

    let result;
    try {
      result = await browser.runtime.sendMessage({ type: "getQueues" });
    } catch {
      result = null;
    }

    if (!result || typeof result !== "object") {
      showStatus(I18N.t("settings.no_response"), "error");
      els.status.scrollIntoView({ block: "nearest" });
      return;
    }
    if (!result.ok) {
      const message =
        typeof result.message === "string" && result.message !== ""
          ? result.message
          : I18N.t("settings.load_failed");
      showStatus(message, result.kind === "auth" ? "auth" : "error");
      els.status.scrollIntoView({ block: "nearest" });
      return;
    }

    const queues = normalizeQueues(result.queues);
    const available = new Set(queues.map((queue) => queue.id));
    renderQueues(
      queues,
      Array.from(checked).filter((id) => available.has(id)),
      "settings.no_queues"
    );

    try {
      await browser.storage.local.set({ queues });
    } catch {
      showStatus(I18N.t("settings.queues_save_failed"), "warn");
      els.status.scrollIntoView({ block: "nearest" });
      return;
    }

    if (normalized.insecure) {
      showStatus(I18N.t("settings.queues_loaded_insecure"), "warn");
    } else {
      showStatus(I18N.t("settings.queues_loaded"), "ok");
    }
  } finally {
    setBusy(false);
    updateServiceLink();
  }
}

async function handleSubmit(event) {
  event.preventDefault();
  if (busy) {
    return;
  }
  const normalized = validatedServerUrl();
  if (!normalized) {
    return;
  }

  const checked = checkedQueueIds();
  els.serverUrl.value = normalized.url;
  els.extToken.value = els.extToken.value.trim();
  updateServiceLink();
  setBusy(true);

  try {
    await browser.storage.local.set({
      serverUrl: normalized.url,
      extToken: els.extToken.value,
      enabledQueues: checked
    });
    savedEnabledIds = checked;
    if (normalized.insecure) {
      showStatus(I18N.t("settings.saved_insecure"), "warn");
    } else {
      showStatus(I18N.t("settings.saved"), "ok");
    }
  } catch {
    showStatus(I18N.t("settings.save_failed"), "error");
  } finally {
    setBusy(false);
    updateServiceLink();
  }
}

async function handleLanguageChange() {
  const previous = savedLang;
  const choice =
    els.uiLang.value === "ru" || els.uiLang.value === "en"
      ? els.uiLang.value
      : "auto";

  try {
    await browser.storage.local.set({ lang: choice });
  } catch {
    els.uiLang.value = previous;
    showStatus(I18N.t("settings.save_failed"), "error");
    return;
  }

  savedLang = choice;
  await I18N.init();

  const checked = checkedQueueIds();
  renderQueues(lastRenderedQueues, checked, lastRenderedEmptyKey);
  hideStatus();
  hideServerError();
}

function bindEvents() {
  els.form.addEventListener("submit", (event) => {
    void handleSubmit(event);
  });
  els.loadQueues.addEventListener("click", () => {
    void handleLoadQueues();
  });
  els.uiLang.addEventListener("change", () => {
    void handleLanguageChange();
  });
  els.serverUrl.addEventListener("input", () => {
    hideServerError();
    updateServiceLink();
  });
  els.openService.addEventListener("click", (event) => {
    if (els.openService.getAttribute("aria-disabled") === "true") {
      event.preventDefault();
    }
  });
}

async function init() {
  await I18N.init();
  bindEvents();
  updateServiceLink();

  let stored;
  try {
    stored = await browser.storage.local.get({
      serverUrl: "",
      extToken: "",
      queues: [],
      enabledQueues: [],
      lang: "auto"
    });
  } catch {
    renderQueues([], [], "settings.not_loaded");
    updateServiceLink();
    showStatus(I18N.t("settings.settings_load_failed"), "error");
    return;
  }

  const serverUrl = typeof stored.serverUrl === "string" ? stored.serverUrl.trim() : "";
  const extToken = typeof stored.extToken === "string" ? stored.extToken : "";
  const queues = normalizeQueues(stored.queues);
  savedEnabledIds = Array.isArray(stored.enabledQueues)
    ? stored.enabledQueues.filter((id) => typeof id === "string")
    : [];
  savedLang = stored.lang === "ru" || stored.lang === "en" ? stored.lang : "auto";

  els.serverUrl.value = serverUrl;
  els.extToken.value = extToken;
  els.uiLang.value = savedLang;
  renderQueues(queues, savedEnabledIds, "settings.not_loaded");
  updateServiceLink();
}

void init().catch(() => {
  renderQueues([], [], "settings.not_loaded");
  updateServiceLink();
  showStatus(I18N.t("settings.settings_load_failed"), "error");
});
