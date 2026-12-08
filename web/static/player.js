// YouTube iframe player: click-to-play, ENDED bookkeeping, failure panels.

import { apiFetch, onSnapshot, select, state } from "./app.js";

const AUTOPLAY_CHECK_MS = 1_000;
const VIDEO_ID_PATTERN = /^[A-Za-z0-9_-]{11}$/;

const WATCH_LABEL = "Смотреть";
const WATCH_NEXT_LABEL = "Смотреть следующее";

const PLAYER_ERRORS = {
  2: "Видео нельзя воспроизвести",
  5: "Ошибка воспроизведения",
  100: "Видео удалено или недоступно",
  101: "Владелец запретил встраивание этого видео",
  150: "Владелец запретил встраивание этого видео",
};

const area = document.querySelector("#player-area");
const placeholder = area.querySelector(".player-placeholder");
const queueList = document.querySelector("#queue-list");
const recentList = document.querySelector("#recent-list");
const statusMessage = document.querySelector("#add-msg");

const overlay = document.createElement("div");
overlay.className = "player-overlay";
overlay.hidden = true;

const overlayThumb = document.createElement("img");
overlayThumb.className = "player-overlay-thumb";
overlayThumb.alt = "";

const overlayButton = document.createElement("button");
overlayButton.type = "button";
overlayButton.className = "player-button";
overlay.append(overlayThumb, overlayButton);

const panel = document.createElement("div");
panel.className = "player-panel";
panel.hidden = true;

const panelMessage = document.createElement("p");
const panelActions = document.createElement("div");
panelActions.className = "player-panel-actions";
panel.append(panelMessage, panelActions);

const mount = document.createElement("div");
mount.className = "player-mount";

area.append(mount, overlay, panel);

let apiPromise = null;
let ytPlayer = null;
let activeItem = null;
let overlayItem = null;
let watchInFlight = false;
let starting = false;
let autoplayTimer = 0;

function refreshStage() {
  const idle = overlay.hidden && panel.hidden && mount.childElementCount === 0;
  placeholder.hidden = !idle;
}

function showOverlay(item, label) {
  overlayItem = item;
  overlayButton.textContent = label;
  if (typeof item.thumbnail === "string" && item.thumbnail !== "") {
    overlayThumb.src = item.thumbnail;
    overlayThumb.hidden = false;
  } else {
    overlayThumb.removeAttribute("src");
    overlayThumb.hidden = true;
  }
  panel.hidden = true;
  overlay.hidden = false;
  refreshStage();
}

function showPanel(message, actions) {
  panelMessage.textContent = message;
  panelActions.replaceChildren();

  for (const action of actions) {
    const button = document.createElement("button");
    button.type = "button";
    button.className = action.primary
      ? "player-button"
      : "player-button player-button--ghost";
    button.textContent = action.label;
    button.addEventListener("click", action.onClick);
    panelActions.append(button);
  }

  overlay.hidden = true;
  panel.hidden = false;
  refreshStage();
}

function watchedPath(item) {
  const queue = encodeURIComponent(state.queueId ?? "");
  const id = encodeURIComponent(String(item.id));
  return `/api/queues/${queue}/items/${id}/watched`;
}

function startSecondsOf(item) {
  const value = Number(item.startSeconds);
  return Number.isFinite(value) && value > 0 ? Math.floor(value) : 0;
}

function pendingItems() {
  const snapshot = state.snapshot;
  return Array.isArray(snapshot && snapshot.items) ? snapshot.items : [];
}

function destroyPlayer() {
  window.clearTimeout(autoplayTimer);
  if (ytPlayer !== null) {
    try {
      ytPlayer.destroy();
    } catch {
      // The iframe can already be gone if YouTube tore it down first.
    }
    ytPlayer = null;
  }
  mount.replaceChildren();
  refreshStage();
}

function clearPlayer() {
  destroyPlayer();
  activeItem = null;
  overlayItem = null;
  overlay.hidden = true;
  panel.hidden = true;
  refreshStage();
  selectItem(null);
}

function ensureApi() {
  if (apiPromise !== null) return apiPromise;

  apiPromise = new Promise((resolve, reject) => {
    const previous = window.onYouTubeIframeAPIReady;
    window.onYouTubeIframeAPIReady = () => {
      if (typeof previous === "function") previous();
      resolve();
    };

    const script = document.createElement("script");
    script.src = "https://www.youtube.com/iframe_api";
    script.async = true;
    script.addEventListener("error", () => {
      apiPromise = null;
      reject(new Error("iframe_api failed to load"));
    });
    document.head.append(script);
  });
  return apiPromise;
}

function scheduleAutoplayCheck(blockedLabel) {
  window.clearTimeout(autoplayTimer);
  autoplayTimer = window.setTimeout(() => {
    if (ytPlayer === null) return;
    const value = ytPlayer.getPlayerState();
    if (
      value === window.YT.PlayerState.PLAYING ||
      value === window.YT.PlayerState.BUFFERING
    ) {
      return;
    }
    // Autoplay policy or a stalled frame kept the video from starting.
    showOverlay(activeItem, blockedLabel);
  }, AUTOPLAY_CHECK_MS);
}

async function startPlayback(item, blockedLabel = WATCH_LABEL) {
  if (starting) return;
  if (!item || typeof item.videoId !== "string" || !VIDEO_ID_PATTERN.test(item.videoId)) {
    showUnavailable(item);
    return;
  }

  starting = true;
  try {
    await ensureApi();
  } catch {
    starting = false;
    showPanel("Не удалось загрузить плеер YouTube", [
      {
        label: "Повторить",
        primary: true,
        onClick: () => void startPlayback(item, blockedLabel),
      },
    ]);
    return;
  }

  starting = false;
  overlay.hidden = true;
  panel.hidden = true;
  activeItem = item;
  refreshStage();

  if (ytPlayer === null) {
    const target = document.createElement("div");
    mount.replaceChildren(target);
    ytPlayer = new window.YT.Player(target, {
      videoId: item.videoId,
      width: "100%",
      height: "100%",
      playerVars: {
        origin: window.location.origin,
        start: startSecondsOf(item),
      },
      events: {
        onReady: () => {
          ytPlayer.playVideo();
          scheduleAutoplayCheck(blockedLabel);
        },
        onStateChange: handleStateChange,
        onError: handlePlayerError,
      },
    });
    refreshStage();
  } else {
    ytPlayer.loadVideoById({
      videoId: item.videoId,
      startSeconds: startSecondsOf(item),
    });
    scheduleAutoplayCheck(blockedLabel);
  }
}

function handleStateChange(event) {
  if (event.data === window.YT.PlayerState.PLAYING) {
    window.clearTimeout(autoplayTimer);
    overlay.hidden = true;
    refreshStage();
  } else if (event.data === window.YT.PlayerState.ENDED) {
    window.clearTimeout(autoplayTimer);
    handleEnded();
  }
}

function handleEnded() {
  const item = activeItem;
  if (item === null) return;
  void completeWatched(item, "ended");
}

function showUnavailable(item) {
  activeItem = item ?? null;
  const actions =
    activeItem === null
      ? []
      : [
          {
            label: "Пропустить",
            primary: true,
            onClick: () => void completeWatched(activeItem, "skipped"),
          },
        ];
  showPanel("Видео недоступно", actions);
}

function showWatchedFailurePanel(item, reason) {
  showPanel("Не удалось отметить видео просмотренным", [
    {
      label: "Повторить",
      primary: true,
      onClick: () => void completeWatched(item, reason),
    },
    {
      label: "Дальше без сохранения",
      primary: false,
      onClick: () => advanceLocally(item),
    },
  ]);
}

async function completeWatched(item, reason) {
  if (watchInFlight) return;

  watchInFlight = true;
  overlay.hidden = true;
  panel.hidden = true;
  refreshStage();

  try {
    await apiFetch(watchedPath(item), {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ reason }),
    });
    await advanceAfterServerWatch(item);
  } catch (error) {
    if (error.name === "SessionExpiredError") return;
    if (error.name === "ApiError" && error.status === 404) {
      advanceLocally(item);
      return;
    }
    showWatchedFailurePanel(item, reason);
  } finally {
    watchInFlight = false;
  }
}

async function advanceAfterServerWatch(watchedItem) {
  let head = null;

  try {
    const queue = encodeURIComponent(state.queueId ?? "");
    const response = await apiFetch(`/api/queues/${queue}`);
    const snapshot = await response.json();
    const items = Array.isArray(snapshot.items) ? snapshot.items : [];
    head = items.length > 0 ? items[0] : null;
  } catch {
    // The watched POST succeeded, so a missing refresh only delays the list
    // update; pick the next known row instead of stalling the player.
    head =
      pendingItems().find((entry) => entry && entry.id !== watchedItem.id) ??
      null;
  }

  if (head === null) {
    clearPlayer();
    return;
  }

  selectItem(head);
  void startPlayback(head, WATCH_NEXT_LABEL);
}

function advanceLocally(watchedItem) {
  const head =
    pendingItems().find((entry) => entry && entry.id !== watchedItem.id) ??
    null;

  if (head === null) {
    clearPlayer();
    return;
  }

  selectItem(head);
  void startPlayback(head, WATCH_NEXT_LABEL);
}

function handlePlayerError(event) {
  const code = event && typeof event.data === "number" ? event.data : 0;
  const item = activeItem;
  destroyPlayer();
  showPanel(PLAYER_ERRORS[code] ?? "Видео недоступно", [
    {
      label: "Пропустить",
      primary: true,
      onClick: () => void completeWatched(item, "skipped"),
    },
  ]);
}

function selectItem(item) {
  select(item);
  syncCurrentHighlight();
}

function syncCurrentHighlight() {
  const selectedId =
    state.selected !== null && Number.isInteger(state.selected.id)
      ? String(state.selected.id)
      : null;

  for (const row of queueList.querySelectorAll(".queue-item[data-item-id]")) {
    row.classList.toggle("queue-item--current", row.dataset.itemId === selectedId);
  }
}

function clearActionError() {
  if (statusMessage.dataset.state === "error") {
    statusMessage.textContent = "";
    statusMessage.dataset.state = "";
  }
}

function reportActionError(error, message) {
  if (error.name === "SessionExpiredError") return;
  statusMessage.textContent = error.name === "ApiError" ? message : "Нет соединения";
  statusMessage.dataset.state = "error";
}

function queuePath() {
  return `/api/queues/${encodeURIComponent(state.queueId ?? "")}`;
}

function findPendingItem(id) {
  return pendingItems().find((entry) => entry && entry.id === id) ?? null;
}

async function deferItem(id) {
  if (state.expired) return;

  try {
    await apiFetch(`${queuePath()}/items/${encodeURIComponent(String(id))}/defer`, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
    });
    clearActionError();
  } catch (error) {
    reportActionError(error, "Не удалось перенести в конец");
  }
}

async function skipItem(id) {
  if (state.expired) return;

  const item = findPendingItem(id);
  if (item === null) return;

  if (state.selected !== null && state.selected.id === id) {
    // Skipping the current video reuses the ENDED path: post, then advance.
    void completeWatched(item, "skipped");
    return;
  }

  try {
    await apiFetch(watchedPath(item), {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ reason: "skipped" }),
    });
    clearActionError();
  } catch (error) {
    reportActionError(error, "Не удалось пропустить");
  }
}

async function returnItem(id) {
  if (state.expired) return;

  try {
    await apiFetch(`${queuePath()}/items/${encodeURIComponent(String(id))}/return`, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
    });
    clearActionError();
  } catch (error) {
    reportActionError(error, "Не удалось вернуть");
  }
}

async function forgetItem(id) {
  if (state.expired) return;

  try {
    await apiFetch(`${queuePath()}/recent/${encodeURIComponent(String(id))}`, {
      method: "DELETE",
    });
    clearActionError();
  } catch (error) {
    reportActionError(error, "Не удалось удалить");
  }
}

function handleRowAction(button) {
  const row = button.closest(".queue-item[data-item-id]");
  if (row === null) return;

  const id = Number(row.dataset.itemId);
  if (!Number.isInteger(id)) return;

  switch (button.dataset.action) {
    case "defer":
      void deferItem(id);
      break;
    case "skip":
      void skipItem(id);
      break;
    case "return":
      void returnItem(id);
      break;
    case "forget":
      void forgetItem(id);
      break;
  }
}

queueList.addEventListener("click", (event) => {
  const button = event.target.closest("button[data-action]");
  if (button !== null && queueList.contains(button)) {
    handleRowAction(button);
    return;
  }

  const row = event.target.closest(".queue-item[data-item-id]");
  if (row === null || !queueList.contains(row)) return;

  const item = findPendingItem(Number(row.dataset.itemId));
  if (item === null) return;

  selectItem(item);
  void startPlayback(item);
});

recentList.addEventListener("click", (event) => {
  const button = event.target.closest("button[data-action]");
  if (button !== null && recentList.contains(button)) handleRowAction(button);
});

overlayButton.addEventListener("click", () => {
  const item = overlayItem;
  if (starting || item === null) return;

  if (ytPlayer !== null && activeItem !== null && activeItem.id === item.id) {
    overlay.hidden = true;
    ytPlayer.playVideo();
    scheduleAutoplayCheck(WATCH_LABEL);
    return;
  }

  void startPlayback(item, WATCH_LABEL);
});

onSnapshot((snapshot) => {
  if (state.expired || state.notFound) return;

  if (state.selected !== null) {
    // Rows are rebuilt on every snapshot; re-apply the current-item mark.
    syncCurrentHighlight();
    return;
  }

  const items = Array.isArray(snapshot.items) ? snapshot.items : [];
  if (items.length > 0) {
    selectItem(items[0]);
    showOverlay(items[0], WATCH_LABEL);
  } else {
    overlayItem = null;
    overlay.hidden = true;
    refreshStage();
  }
});

refreshStage();
