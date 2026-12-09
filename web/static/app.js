// Queue page: snapshot state, JSON API access, live updates, and rendering.

const I18N = window.I18N;

export function t(key, params) {
  return I18N.t(key, params);
}

const QUEUE_PATH = /^\/q\/([^/]+)\/?$/;
const NAV_REFRESH_MS = 15_000;
const POLL_INTERVAL_MS = 10_000;
const MAX_CONSECUTIVE_SSE_ERRORS = 2;
const TAB_STORAGE_KEY = "ytqueue.sidebar.tab";

const CONNECTION_KEYS = {
  pending: "app.connection.pending",
  online: "app.connection.online",
  offline: "app.connection.offline",
};

const dom = {
  nav: document.querySelector("#queue-nav"),
  indicator: document.querySelector("#conn-indicator"),
  bannerConn: document.querySelector("#banner-conn"),
  bannerAuth: document.querySelector("#banner-auth"),
  reloadButton: document.querySelector("#banner-auth button"),
  addForm: document.querySelector("#add-form"),
  addInput: document.querySelector("#add-url"),
  addSubmit: document.querySelector("#add-form button[type='submit']"),
  addMsg: document.querySelector("#add-msg"),
  sidebarTabs: document.querySelector("#sidebar-tabs"),
  tabButtons: Array.from(
    document.querySelectorAll('#sidebar-tabs [role="tab"]'),
  ),
  queuePanel: document.querySelector("#panel-queue"),
  recentPanel: document.querySelector("#panel-recent"),
  queueList: document.querySelector("#queue-list"),
  queueEmpty: document.querySelector("#queue-empty"),
  recentList: document.querySelector("#recent-list"),
  recentEmpty: document.querySelector("#recent-empty"),
  nowTitle: document.querySelector("#now-title"),
  nowAuthor: document.querySelector("#now-author"),
  playerArea: document.querySelector("#player-area"),
};

function readStoredTab() {
  try {
    const value = localStorage.getItem(TAB_STORAGE_KEY);
    return value === "queue" || value === "recent" ? value : "queue";
  } catch {
    return "queue";
  }
}

function activateTab(tab, { persist = true, focus = false } = {}) {
  const next = tab === "recent" ? "recent" : "queue";
  let selectedButton = null;

  for (const button of dom.tabButtons) {
    const selected = button.id === `tab-${next}`;
    if (selected) selectedButton = button;
    button.setAttribute("aria-selected", selected ? "true" : "false");
    button.tabIndex = selected ? 0 : -1;
  }

  dom.queuePanel.hidden = next !== "queue";
  dom.recentPanel.hidden = next !== "recent";

  if (focus && selectedButton !== null) selectedButton.focus();

  if (persist) {
    try {
      localStorage.setItem(TAB_STORAGE_KEY, next);
    } catch {
      // Storage may be blocked; the choice still applies to this page.
    }
  }
}

function initSidebarTabs() {
  activateTab(readStoredTab(), { persist: false });

  dom.sidebarTabs.addEventListener("click", (event) => {
    const button = event.target.closest('[role="tab"]');
    if (button === null || !dom.sidebarTabs.contains(button)) return;
    activateTab(button.id === "tab-recent" ? "recent" : "queue", {});
  });

  dom.sidebarTabs.addEventListener("keydown", (event) => {
    if (event.altKey || event.ctrlKey || event.metaKey) return;

    const current = event.target.closest('[role="tab"]');
    if (current === null || !dom.sidebarTabs.contains(current)) return;

    let tab = null;
    switch (event.key) {
      case "ArrowLeft":
      case "ArrowRight":
        tab = current.id === "tab-queue" ? "recent" : "queue";
        break;
      case "Home":
        tab = "queue";
        break;
      case "End":
        tab = "recent";
        break;
      default:
        return;
    }

    event.preventDefault();
    activateTab(tab, { focus: true });
  });
}

export const state = {
  queueId: null,
  snapshot: null,
  selected: null,
  connection: "pending",
  expired: false,
  notFound: false,
};

const snapshotListeners = new Set();

let eventSource = null;
let eventSourceFailures = 0;
let probing = false;
let pollTimer = null;
let pollInFlight = false;
let navTimer = null;
let navInFlight = false;
let connectionEpoch = 0;
let addInFlight = false;

class ApiError extends Error {
  constructor(status, code, message) {
    super(message);
    this.name = "ApiError";
    this.status = status;
    this.code = code;
  }
}

class SessionExpiredError extends Error {
  constructor() {
    super("session expired");
    this.name = "SessionExpiredError";
  }
}

export async function apiFetch(input, init = {}) {
  const response = await fetch(input, {
    ...init,
    redirect: "manual",
    cache: "no-store",
    credentials: "same-origin",
  });

  if (
    response.status === 401 ||
    response.status === 403 ||
    response.type === "opaqueredirect"
  ) {
    enterExpiredSession();
    throw new SessionExpiredError();
  }

  if (!response.ok) {
    let code = "unknown_error";
    let message = `HTTP ${response.status}`;
    try {
      const payload = await response.json();
      const detail = payload && payload.error;
      if (detail && typeof detail === "object") {
        if (typeof detail.code === "string") code = detail.code;
        if (typeof detail.message === "string") message = detail.message;
      }
    } catch {
      // Proxies and auth layers may answer errors with HTML.
    }
    throw new ApiError(response.status, code, message);
  }

  return response;
}

export function onSnapshot(listener) {
  snapshotListeners.add(listener);
  if (state.snapshot !== null) listener(state.snapshot);
  return () => {
    snapshotListeners.delete(listener);
  };
}

export function select(item) {
  state.selected = item ?? null;
  if (!state.selected) {
    dom.nowTitle.textContent = I18N.t("item.nothing_selected");
    dom.nowAuthor.textContent = I18N.t("item.select_from_queue");
    delete dom.playerArea.dataset.short;
  } else {
    dom.nowTitle.textContent =
      typeof state.selected.title === "string" ? state.selected.title : "";
    dom.nowAuthor.textContent =
      typeof state.selected.author === "string" ? state.selected.author : "";

    if (state.selected.isShort) dom.playerArea.dataset.short = "true";
    else delete dom.playerArea.dataset.short;
  }

  const selectedId =
    state.selected !== null && Number.isInteger(state.selected.id)
      ? String(state.selected.id)
      : null;

  for (const row of dom.queueList.querySelectorAll(".queue-item[data-item-id]")) {
    row.classList.toggle("queue-item--current", row.dataset.itemId === selectedId);
  }
}

function queueApiPath(queueId) {
  return `/api/queues/${encodeURIComponent(queueId)}`;
}

function eventsApiPath(queueId) {
  return `${queueApiPath(queueId)}/events`;
}

async function readJSON(response) {
  try {
    return await response.json();
  } catch {
    throw new ApiError(response.status, "invalid_response", "invalid JSON response");
  }
}

async function fetchSnapshot() {
  const response = await apiFetch(queueApiPath(state.queueId));
  return readJSON(response);
}

function enterExpiredSession() {
  if (state.expired) return;
  state.expired = true;
  stopNavRefresh();
  stopPolling();
  closeEvents();
  hideConnBanner();
  setConnection("offline");
  dom.bannerAuth.hidden = false;
  dom.addInput.disabled = true;
  if (dom.addSubmit) dom.addSubmit.disabled = true;
  dom.addMsg.textContent = "";
  dom.addMsg.dataset.state = "";
}

function setConnection(value) {
  state.connection = value;
  dom.indicator.dataset.state = value;
  const key = CONNECTION_KEYS[value];
  dom.indicator.textContent = key ? I18N.t(key) : "";
}

function showConnBanner() {
  if (state.expired) return;
  dom.bannerConn.hidden = false;
}

function hideConnBanner() {
  dom.bannerConn.hidden = true;
}

function startNavRefresh() {
  if (navTimer !== null) return;
  navTimer = window.setInterval(() => {
    void refreshNav();
  }, NAV_REFRESH_MS);
}

function stopNavRefresh() {
  if (navTimer === null) return;
  window.clearInterval(navTimer);
  navTimer = null;
}

async function refreshNav() {
  if (state.expired || state.notFound) {
    stopNavRefresh();
    return;
  }
  if (navInFlight) return;

  navInFlight = true;
  try {
    const response = await apiFetch("/api/queues");
    const payload = await readJSON(response);
    if (!state.expired && !state.notFound && Array.isArray(payload.queues)) {
      renderNav(payload.queues);
    }
  } catch (error) {
    if (error instanceof SessionExpiredError) return;
    if (state.expired || state.notFound) stopNavRefresh();
    // Header counts are best-effort; the SSE stream owns the connection state.
  } finally {
    navInFlight = false;
  }
}

function startPolling() {
  if (pollTimer !== null || state.expired || state.notFound) return;
  pollTimer = window.setInterval(() => {
    void pollSnapshot();
  }, POLL_INTERVAL_MS);
}

function stopPolling() {
  if (pollTimer === null) return;
  window.clearInterval(pollTimer);
  pollTimer = null;
}

async function pollSnapshot() {
  if (pollInFlight || state.expired || state.notFound) return;

  pollInFlight = true;
  try {
    const snapshot = await fetchSnapshot();
    if (state.expired || state.notFound) return;
    stopPolling();
    hideConnBanner();
    applySnapshot(snapshot);
    setConnection("pending");
    openEvents();
  } catch (error) {
    if (error instanceof SessionExpiredError || state.expired || state.notFound) return;
    if (error instanceof ApiError && error.code === "queue_not_found") {
      showQueueNotFound();
      return;
    }
    // Keep the banner up and try again on the next tick.
  } finally {
    pollInFlight = false;
  }
}

function openEvents() {
  if (state.expired || state.notFound || state.queueId === null) return;

  closeEvents();
  const source = new EventSource(eventsApiPath(state.queueId));
  eventSource = source;
  eventSourceFailures = 0;

  source.addEventListener("snapshot", (event) => {
    if (source !== eventSource) return;
    eventSourceFailures = 0;
    stopPolling();
    hideConnBanner();
    setConnection("online");
    const snapshot = parseSnapshot(event.data);
    if (snapshot !== null) applySnapshot(snapshot);
  });

  source.addEventListener("error", () => {
    if (source !== eventSource) return;
    eventSourceFailures += 1;
    if (eventSourceFailures < MAX_CONSECUTIVE_SSE_ERRORS) {
      setConnection("pending");
      return;
    }
    if (!probing) void probeConnection();
  });
}

function closeEvents() {
  if (eventSource === null) return;
  const source = eventSource;
  eventSource = null;
  source.close();
}

async function probeConnection() {
  if (probing || state.expired || state.notFound) return;

  probing = true;
  const epoch = connectionEpoch;
  try {
    const snapshot = await fetchSnapshot();
    if (state.expired || state.notFound) return;
    if (epoch !== connectionEpoch) return;
    stopPolling();
    hideConnBanner();
    applySnapshot(snapshot);
    setConnection("pending");
    openEvents();
  } catch (error) {
    if (error instanceof SessionExpiredError || state.expired || state.notFound) return;
    if (error instanceof ApiError && error.code === "queue_not_found") {
      showQueueNotFound();
      return;
    }
    if (epoch !== connectionEpoch) return;
    closeEvents();
    setConnection("offline");
    showConnBanner();
    startPolling();
  } finally {
    probing = false;
  }
}

function parseSnapshot(data) {
  try {
    return JSON.parse(data);
  } catch (error) {
    console.error("Malformed snapshot frame", error);
    return null;
  }
}

function applySnapshot(snapshot) {
  if (snapshot === null || snapshot.id !== state.queueId) return;

  state.snapshot = snapshot;
  connectionEpoch += 1;
  if (typeof snapshot.label === "string" && snapshot.label !== "") {
    document.title = snapshot.label;
  }

  renderNav(snapshot.queues);
  renderPendingItems(dom.queueList, snapshot.items, dom.queueEmpty);
  renderRecentItems(dom.recentList, snapshot.recent, dom.recentEmpty);

  for (const listener of [...snapshotListeners]) listener(snapshot);
}

const navEntries = new Map();

function renderNav(queues) {
  const rows = Array.isArray(queues) ? queues : [];
  const seen = new Set();

  for (const queue of rows) {
    if (!queue || typeof queue.id !== "string") continue;

    let entry = navEntries.get(queue.id);
    if (!entry) {
      const link = document.createElement("a");
      link.href = `/q/${encodeURIComponent(queue.id)}`;
      const label = document.createElement("span");
      const count = document.createElement("span");
      count.className = "count";
      link.append(label, count);
      entry = { link, label, count };
      navEntries.set(queue.id, entry);
      dom.nav.append(link);
    }

    entry.label.textContent =
      typeof queue.label === "string" ? queue.label : queue.id;
    entry.count.textContent = formatCount(queue.pending);
    if (queue.id === state.queueId) {
      entry.link.setAttribute("aria-current", "page");
    } else {
      entry.link.removeAttribute("aria-current");
    }
    seen.add(queue.id);
  }

  for (const [id, entry] of navEntries) {
    if (seen.has(id)) continue;
    entry.link.remove();
    navEntries.delete(id);
  }
}

function formatCount(value) {
  return Number.isInteger(value) && value >= 0 ? String(value) : "0";
}

function itemRowShell(item) {
  const row = document.createElement("li");
  row.className = "queue-item";
  if (Number.isInteger(item.id)) row.dataset.itemId = String(item.id);

  const thumb = document.createElement("img");
  thumb.className = "queue-item-thumb";
  thumb.alt = "";
  thumb.loading = "lazy";
  thumb.width = 96;
  thumb.height = 54;
  if (typeof item.thumbnail === "string" && item.thumbnail !== "") {
    thumb.src = item.thumbnail;
  }

  const body = document.createElement("div");
  body.className = "queue-item-body";

  const title = document.createElement("div");
  title.className = "queue-item-title";
  title.textContent = typeof item.title === "string" ? item.title : "";
  body.append(title);

  if (typeof item.author === "string" && item.author !== "") {
    const author = document.createElement("small");
    author.className = "queue-item-author";
    author.textContent = item.author;
    body.append(author);
  }

  return { row, thumb, body, identified: Number.isInteger(item.id) };
}

function rowActionButton(label, action) {
  const button = document.createElement("button");
  button.type = "button";
  button.className = "queue-item-action";
  button.dataset.action = action;
  button.textContent = label;
  return button;
}

function rowActions(...buttons) {
  const container = document.createElement("div");
  container.className = "queue-item-actions";
  container.append(...buttons);
  return container;
}

function replaceRows(list, itemsValue, empty, buildRow) {
  const items = Array.isArray(itemsValue) ? itemsValue : [];
  const fragment = document.createDocumentFragment();

  for (const item of items) {
    if (!item) continue;
    fragment.append(buildRow(item));
  }

  list.replaceChildren(fragment);
  empty.hidden = items.length !== 0;
}

function renderPendingItems(list, itemsValue, empty) {
  replaceRows(list, itemsValue, empty, (item) => {
    const { row, thumb, body, identified } = itemRowShell(item);
    if (identified) {
      row.append(
        thumb,
        body,
        rowActions(
          rowActionButton(I18N.t("item.defer"), "defer"),
          rowActionButton(I18N.t("item.skip"), "skip"),
        ),
      );
    } else {
      row.append(thumb, body);
    }
    return row;
  });
}

function renderRecentItems(list, itemsValue, empty) {
  replaceRows(list, itemsValue, empty, (item) => {
    const { row, thumb, body, identified } = itemRowShell(item);

    const reason = document.createElement("small");
    reason.className = "queue-item-reason";
    reason.textContent =
      item.watchedReason === "skipped"
        ? I18N.t("item.reason_skipped")
        : I18N.t("item.reason_watched");
    body.append(reason);

    if (identified) {
      row.append(
        thumb,
        body,
        rowActions(
          rowActionButton(I18N.t("item.return"), "return"),
          rowActionButton(I18N.t("item.forget"), "forget"),
        ),
      );
    } else {
      row.append(thumb, body);
    }
    return row;
  });
}

function showQueueNotFound() {
  if (state.expired || state.notFound) return;

  state.notFound = true;
  stopNavRefresh();
  stopPolling();
  closeEvents();
  state.snapshot = null;
  renderNotFoundCopy();

  renderNav([]);
  dom.addForm.hidden = true;
  dom.sidebarTabs.hidden = true;
  dom.queuePanel.hidden = false;
  dom.recentPanel.hidden = true;
  dom.queueList.replaceChildren();
  dom.queueEmpty.hidden = false;
  dom.recentList.replaceChildren();
  dom.recentEmpty.hidden = true;

  hideConnBanner();
  dom.bannerAuth.hidden = true;
  setConnection("offline");
}

function renderNotFoundCopy() {
  document.title = I18N.t("queue.not_found");
  dom.queueEmpty.textContent = I18N.t("queue.not_found");
  dom.nowTitle.textContent = I18N.t("queue.not_found");
  dom.nowAuthor.textContent = I18N.t("queue.not_found_hint");
}

function renderLanguage() {
  setConnection(state.connection);
  dom.addMsg.textContent = "";
  dom.addMsg.dataset.state = "";

  if (state.notFound) {
    renderNotFoundCopy();
    return;
  }

  if (state.snapshot !== null) {
    renderNav(state.snapshot.queues);
    renderPendingItems(dom.queueList, state.snapshot.items, dom.queueEmpty);
    renderRecentItems(dom.recentList, state.snapshot.recent, dom.recentEmpty);
  }
  select(state.selected);
}

function addSuccessMessage(result) {
  const payload = result ?? {};
  const noMeta = payload.warning !== null && payload.warning !== undefined;
  if (payload.reactivated) {
    return I18N.t(
      noMeta ? "queue.add.reactivated_no_meta" : "queue.add.reactivated",
    );
  }
  if (payload.duplicate) {
    return I18N.t(noMeta ? "queue.add.duplicate_no_meta" : "queue.add.duplicate");
  }
  return I18N.t(noMeta ? "queue.add.success_no_meta" : "queue.add.success");
}

function addErrorMessage(error) {
  if (error.code === "invalid_url") return I18N.t("err.invalid_url");
  if (error.code === "queue_not_found") return I18N.t("err.queue_not_found");
  if (error.status === 415 || error.code === "unsupported_media_type") {
    return I18N.t("err.unsupported_media_type");
  }
  return I18N.t("err.add_failed");
}

async function handleAddSubmit(event) {
  event.preventDefault();
  if (addInFlight || state.expired || state.notFound) return;

  const url = dom.addInput.value.trim();
  if (url === "") return;

  addInFlight = true;
  if (dom.addSubmit) dom.addSubmit.disabled = true;

  try {
    const response = await apiFetch(`${queueApiPath(state.queueId)}/items`, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ url }),
    });
    const result = await readJSON(response);
    dom.addInput.value = "";
    dom.addMsg.textContent = addSuccessMessage(result);
    // "" removes the attribute; the success note has no tone.
    dom.addMsg.dataset.state =
      result && result.warning !== null && result.warning !== undefined
        ? "warn"
        : "";
    if (pollTimer !== null) void pollSnapshot();
  } catch (error) {
    if (error instanceof SessionExpiredError) return;
    dom.addMsg.textContent =
      error instanceof ApiError ? addErrorMessage(error) : I18N.t("err.network");
    dom.addMsg.dataset.state = "error";
  } finally {
    addInFlight = false;
    if (dom.addSubmit && !state.expired) dom.addSubmit.disabled = false;
  }
}

async function loadInitialSnapshot() {
  try {
    const snapshot = await fetchSnapshot();
    if (state.expired || state.notFound) return;
    hideConnBanner();
    applySnapshot(snapshot);
    setConnection("pending");
    openEvents();
  } catch (error) {
    if (error instanceof SessionExpiredError) return;
    if (state.expired || state.notFound) return;
    if (error instanceof ApiError && error.code === "queue_not_found") {
      showQueueNotFound();
      return;
    }
    setConnection("offline");
    showConnBanner();
    startPolling();
  }
}

function queueIdFromPath() {
  const match = QUEUE_PATH.exec(window.location.pathname);
  if (!match) return null;
  try {
    const queueId = decodeURIComponent(match[1]);
    return queueId === "" ? null : queueId;
  } catch {
    return null;
  }
}

function boot() {
  initSidebarTabs();
  I18N.apply(document);
  document.addEventListener("i18n:change", () => {
    renderLanguage();
  });
  dom.reloadButton.addEventListener("click", () => window.location.reload());
  dom.addForm.addEventListener("submit", (event) => {
    void handleAddSubmit(event);
  });
  dom.queueEmpty.hidden = true;
  dom.recentEmpty.hidden = true;

  const queueId = queueIdFromPath();
  if (queueId === null) {
    showQueueNotFound();
    return;
  }

  state.queueId = queueId;
  setConnection("pending");
  startNavRefresh();
  void loadInitialSnapshot();
}

boot();
