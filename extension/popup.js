"use strict";

const DEFAULTS = {
  serverUrl: "",
  queues: [],
  enabledQueues: []
};

const els = {
  pageHint: document.getElementById("page-hint"),
  queues: document.getElementById("queues"),
  status: document.getElementById("status"),
  openQueue: document.getElementById("open-queue"),
  openOptions: document.getElementById("open-options")
};

let settings = { serverUrl: "", queues: [], enabledQueues: [] };
let currentURL = "";
let tabURLAvailable = false;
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

async function loadSettings() {
  const stored = await browser.storage.local.get(DEFAULTS);
  return {
    serverUrl:
      typeof stored.serverUrl === "string" ? stored.serverUrl.trim().replace(/\/+$/, "") : "",
    queues: normalizeQueues(stored.queues),
    enabledQueues: Array.isArray(stored.enabledQueues)
      ? stored.enabledQueues.filter((id) => typeof id === "string")
      : []
  };
}

function parseYouTubeVideoId(raw) {
  if (typeof raw !== "string" || raw === "") {
    return null;
  }
  let url;
  try {
    url = new URL(raw);
  } catch {
    return null;
  }
  if (url.protocol !== "http:" && url.protocol !== "https:") {
    return null;
  }
  const host = url.hostname.toLowerCase().replace(/^www\./, "");
  const segments = url.pathname.replace(/^\//, "").split("/");
  let id = "";
  if (host === "youtu.be") {
    if (segments.length !== 1) {
      return null;
    }
    id = segments[0];
  } else if (
    host === "youtube.com" ||
    host === "m.youtube.com" ||
    host === "music.youtube.com" ||
    host === "youtube-nocookie.com"
  ) {
    if (segments[0] === "watch" && segments.length === 1) {
      id = url.searchParams.get("v") || "";
    } else if (
      (segments[0] === "shorts" ||
        segments[0] === "embed" ||
        segments[0] === "live" ||
        segments[0] === "v") &&
      segments.length === 2
    ) {
      id = segments[1];
    } else {
      return null;
    }
  } else {
    return null;
  }
  return /^[A-Za-z0-9_-]{11}$/.test(id) ? id : null;
}

function enabledQueueList() {
  const enabled = new Set(settings.enabledQueues);
  return settings.queues.filter((queue) => enabled.has(queue.id));
}

function canSend() {
  return (
    !busy &&
    settings.serverUrl !== "" &&
    currentURL !== "" &&
    enabledQueueList().length > 0
  );
}

function showHint(message) {
  els.pageHint.textContent = message;
  els.pageHint.hidden = false;
}

function hideHint() {
  els.pageHint.textContent = "";
  els.pageHint.hidden = true;
}

function updateHint() {
  if (settings.serverUrl === "") {
    showHint(I18N.t("app.server_not_configured"));
    return;
  }
  if (enabledQueueList().length === 0) {
    showHint(
      I18N.t(
        settings.queues.length === 0
          ? "app.load_queues_hint"
          : "app.select_queues_hint"
      )
    );
    return;
  }
  if (!tabURLAvailable) {
    showHint(I18N.t("app.no_active_tab"));
    return;
  }
  if (currentURL === "") {
    showHint(I18N.t("app.open_youtube_hint"));
    return;
  }
  hideHint();
}

function renderQueues() {
  els.queues.replaceChildren();
  for (const queue of enabledQueueList()) {
    const button = document.createElement("button");
    button.type = "button";
    button.className = "queue";
    button.dataset.queueId = queue.id;
    button.disabled = !canSend();
    button.setAttribute(
      "aria-label",
      I18N.t("queue.pending_aria", { label: queue.label, count: queue.pending })
    );

    const label = document.createElement("span");
    label.className = "queue__label";
    label.textContent = queue.label;

    const count = document.createElement("span");
    count.className = "queue__count";
    count.textContent = String(queue.pending);

    button.append(label, count);
    button.addEventListener("click", () => {
      void sendTo(queue.id);
    });
    els.queues.append(button);
  }
  updateHint();
}

function setQueueButtonsDisabled(disabled) {
  for (const button of els.queues.querySelectorAll(".queue")) {
    button.disabled = disabled;
  }
}

function showStatus(message, state) {
  els.status.textContent = message;
  els.status.dataset.state = state;
  els.status.hidden = false;
}

function updateCount(queue) {
  const button = Array.from(els.queues.querySelectorAll(".queue")).find(
    (candidate) => candidate.dataset.queueId === queue.id
  );
  if (!button) {
    return;
  }
  const count = button.querySelector(".queue__count");
  if (count) {
    count.textContent = String(queue.pending);
  }
  button.setAttribute(
    "aria-label",
    I18N.t("queue.pending_aria", { label: queue.label, count: queue.pending })
  );
}

async function refreshQueues() {
  let result;
  try {
    result = await browser.runtime.sendMessage({ type: "getQueues" });
  } catch {
    showStatus(I18N.t("err.server_unavailable"), "error");
    return;
  }
  if (!result || typeof result !== "object") {
    showStatus(I18N.t("app.no_response"), "error");
    return;
  }
  if (!result.ok) {
    showStatus(result.message, result.kind === "auth" ? "auth" : "error");
    return;
  }
  const serverQueues = new Map(
    normalizeQueues(result.queues).map((queue) => [queue.id, queue])
  );
  let changed = false;
  for (const queue of settings.queues) {
    const serverQueue = serverQueues.get(queue.id);
    if (!serverQueue) {
      continue;
    }
    if (
      queue.label !== serverQueue.label ||
      queue.pending !== serverQueue.pending ||
      queue.recent !== serverQueue.recent
    ) {
      queue.label = serverQueue.label;
      queue.pending = serverQueue.pending;
      queue.recent = serverQueue.recent;
      changed = true;
    }
  }
  if (changed) {
    renderQueues();
    updateOpenQueue();
    void browser.storage.local.set({ queues: settings.queues }).catch(() => {});
  }
  if (els.status.dataset.state === "auth" || els.status.dataset.state === "error") {
    els.status.hidden = true;
    els.status.textContent = "";
    delete els.status.dataset.state;
  }
}

async function sendTo(queueId) {
  if (!canSend()) {
    return;
  }
  busy = true;
  setQueueButtonsDisabled(true);
  let result;
  try {
    result = await browser.runtime.sendMessage({
      type: "send",
      queueId,
      url: currentURL
    });
  } catch {
    result = { ok: false, kind: "network", message: I18N.t("err.server_unavailable") };
  }
  if (!result || typeof result !== "object") {
    result = { ok: false, kind: "network", message: I18N.t("err.server_unavailable") };
  }

  if (result.ok) {
    if (!result.duplicate) {
      const queue = settings.queues.find((candidate) => candidate.id === queueId);
      if (queue) {
        queue.pending += 1;
        if (result.reactivated && queue.recent > 0) {
          queue.recent -= 1;
        }
        updateCount(queue);
        void browser.storage.local.set({ queues: settings.queues }).catch(() => {});
      }
    }
    showStatus(result.message, result.warning ? "warn" : "ok");
  } else {
    showStatus(result.message, result.kind === "auth" ? "auth" : "error");
  }

  busy = false;
  setQueueButtonsDisabled(!canSend());
}

function queueURL() {
  if (settings.serverUrl === "") {
    return "";
  }
  const queue = enabledQueueList()[0];
  if (!queue) {
    return "";
  }
  return `${settings.serverUrl}/q/${encodeURIComponent(queue.id)}`;
}

function updateOpenQueue() {
  els.openQueue.disabled = queueURL() === "";
}

async function currentTab() {
  try {
    const tabs = await browser.tabs.query({ active: true, currentWindow: true });
    return tabs && tabs[0] ? tabs[0] : null;
  } catch {
    return null;
  }
}

function bindActions() {
  els.openOptions.addEventListener("click", async () => {
    try {
      await browser.runtime.openOptionsPage();
    } catch {
      showStatus(I18N.t("app.open_settings_failed"), "error");
    }
  });
  els.openQueue.addEventListener("click", async () => {
    const url = queueURL();
    if (url === "") {
      return;
    }
    try {
      await browser.tabs.create({ url });
    } catch {
      showStatus(I18N.t("app.open_queue_failed"), "error");
    }
  });
}

async function init() {
  await I18N.init();
  bindActions();
  void browser.runtime.sendMessage({ type: "clearBadge" }).catch(() => {});
  settings = await loadSettings();

  const tab = await currentTab();
  const url = tab && typeof tab.url === "string" ? tab.url : "";
  tabURLAvailable = url !== "";
  currentURL = parseYouTubeVideoId(url) ? url : "";

  renderQueues();
  updateOpenQueue();

  if (settings.serverUrl !== "") {
    void refreshQueues();
  }
}

void init().catch(() => {
  showHint(I18N.t("app.settings_load_failed"));
});
